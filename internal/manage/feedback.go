package manage

import (
	"context"
	"errors"
	"html"
	"slices"
	"strconv"
	"strings"

	"goanime/internal/db"
	"goanime/internal/feedback"
	"goanime/internal/i18n"
	"goanime/internal/mail"
)

// Обратная связь в админке (ADR 0019, ответы — ADR 0050): очередь, карточка, состояние,
// внутренняя заметка и ответ письмом. Каждое изменение — в журнал той же транзакцией;
// текст обращения, ответа и адрес в журнал не пишутся.

// FeedbackPageSize — размер страницы очереди.
const FeedbackPageSize = 50

// Лимит ответов одного сотрудника: 10 за 15 минут.
const (
	FeedbackReplyLimit  = 10
	FeedbackReplyWindow = 15 * 60
)

var (
	// ErrReplyNoEmail — у обращения нет адреса для ответа.
	ErrReplyNoEmail = errors.New("manage: нет адреса для ответа")
	// ErrReplyThrottled — превышен лимит ответов сотрудника.
	ErrReplyThrottled = errors.New("manage: слишком много ответов")
	// ErrReplyMailOff — исходящая почта не настроена.
	ErrReplyMailOff = errors.New("manage: почта не настроена")
)

func replyThrottleKey(staffID int64) string {
	return "fb-reply:" + strconv.FormatInt(staffID, 10)
}

// ListFeedback — очередь обращений, новые сверху. category и state — из allowlist (” — все),
// иное значение трактуется как «все»; before/after — курсоры keyset (взаимоисключающие).
func (s Service) ListFeedback(ctx context.Context, category, state string, before, after int64) ([]db.AdminListFeedbackRow, error) {
	if !in(category, feedback.Categories) {
		category = ""
	}
	if !in(state, feedback.States) {
		state = ""
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	rows, err := db.New(s.DB).AdminListFeedback(ctx, db.AdminListFeedbackParams{
		Category: category, State: state, Before: before, After: after, Lim: FeedbackPageSize,
	})
	if err != nil {
		return nil, err
	}
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, nil
}

// Feedback — карточка обращения.
func (s Service) Feedback(ctx context.Context, id int64) (db.AdminGetFeedbackRow, error) {
	r, err := db.New(s.DB).AdminGetFeedback(ctx, id)
	return r, mapErr(err)
}

// ListFeedbackReplies — история ответов, старые сверху.
func (s Service) ListFeedbackReplies(ctx context.Context, id int64) ([]db.AdminListFeedbackRepliesRow, error) {
	rows, err := db.New(s.DB).AdminListFeedbackReplies(ctx, id)
	return rows, mapErr(err)
}

// SetFeedbackState переводит обращение в new/closed/spam (answered — только после письма).
func (s Service) SetFeedbackState(ctx context.Context, a Actor, id int64, state string) error {
	if !in(state, feedback.ManualStates) {
		return Invalid{"state": "Неизвестное состояние."}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		f, err := q.AdminGetFeedback(ctx, id)
		if err != nil {
			return err
		}
		n, err := q.AdminSetFeedbackState(ctx, db.AdminSetFeedbackStateParams{State: state, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, "feedback.state", "feedback", id, map[string]any{"ref": f.Ref, "from": f.State, "to": state})
	})
}

// SetFeedbackNote сохраняет внутреннюю заметку (видна только в админке).
func (s Service) SetFeedbackNote(ctx context.Context, a Actor, id int64, note string) error {
	n, ok := clean(note, true)
	if !ok || runes(n) > feedback.NoteMax {
		return Invalid{"note": "Заметка: до 2000 символов."}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		f, err := q.AdminGetFeedback(ctx, id)
		if err != nil {
			return err
		}
		if f.Note == n {
			return ErrNoChange
		}
		if _, err := q.AdminSetFeedbackNote(ctx, db.AdminSetFeedbackNoteParams{Note: n, ID: id}); err != nil {
			return err
		}
		return audit(ctx, q, a, "feedback.note", "feedback", id, map[string]any{"ref": f.Ref, "chars": runes(n)})
	})
}

// ReplyFeedback отправляет письмо на reply_email и сохраняет ответ. При ошибке почты
// состояние остаётся прежним, строки ответа нет. Mail и ContactEmail задаёт вызывающий
// (web: APP_MAIL_* и APP_CONTACT_EMAIL).
func (s Service) ReplyFeedback(ctx context.Context, a Actor, id int64, body string) error {
	text, ok := clean(body, true)
	if !ok || runes(text) < 1 || runes(text) > feedback.BodyMax {
		return Invalid{"body": "Ответ: от 1 до 5000 символов."}
	}
	if s.Mail == nil {
		return ErrReplyMailOff
	}
	q := db.New(s.DB)
	n, err := q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: replyThrottleKey(a.ID), WindowSecs: FeedbackReplyWindow})
	if err != nil {
		return err
	}
	if n > FeedbackReplyLimit {
		return ErrReplyThrottled
	}
	return s.tx(ctx, func(q *db.Queries) error {
		f, err := q.AdminGetFeedback(ctx, id)
		if err != nil {
			return err
		}
		if !f.ReplyEmail.Valid || f.ReplyEmail.String == "" {
			return ErrReplyNoEmail
		}
		row, err := q.AdminInsertFeedbackReply(ctx, db.AdminInsertFeedbackReplyParams{
			FeedbackID: id, AuthorID: a.ID, Body: text,
		})
		if err != nil {
			return err
		}
		if f.State != "answered" {
			if _, err := q.AdminSetFeedbackState(ctx, db.AdminSetFeedbackStateParams{State: "answered", ID: id}); err != nil {
				return err
			}
		}
		if err := audit(ctx, q, a, "feedback.reply", "feedback", id, map[string]any{"ref": f.Ref, "reply_id": row.ID}); err != nil {
			return err
		}
		msg, err := feedbackReplyMessage(ctx, f, text, s.ContactEmail)
		if err != nil {
			return err
		}
		return s.Mail.Send(ctx, msg)
	})
}

func feedbackReplyLocale(f db.AdminGetFeedbackRow) i18n.Lang {
	if f.Locale == "en" || f.Locale == "ru" {
		return i18n.Parse(f.Locale)
	}
	if f.ViewerLocale == "en" || f.ViewerLocale == "ru" {
		return i18n.Parse(f.ViewerLocale)
	}
	return i18n.RU
}

func feedbackReplyMessage(ctx context.Context, f db.AdminGetFeedbackRow, reply, replyTo string) (mail.Message, error) {
	ctx = i18n.With(ctx, feedbackReplyLocale(f), i18n.ReturnPath(ctx))
	intro := i18n.T(ctx, "mail.feedback_reply.intro", f.Ref)
	label := i18n.T(ctx, "mail.feedback_reply.quote_label")
	footer := i18n.T(ctx, "mail.feedback_reply.footer")
	var quoted strings.Builder
	for _, line := range strings.Split(f.Body, "\n") {
		quoted.WriteString("> ")
		quoted.WriteString(line)
		quoted.WriteString("\n")
	}
	text := intro + "\n\n" + reply + "\n\n" + label + "\n" + quoted.String() + "\n" + footer + "\n"
	htmlBody := "<p>" + html.EscapeString(intro) + "</p>\n<p>" + strings.ReplaceAll(html.EscapeString(reply), "\n", "<br>\n") +
		"</p>\n<p>" + html.EscapeString(label) + "</p>\n<blockquote>" + strings.ReplaceAll(html.EscapeString(f.Body), "\n", "<br>\n") +
		"</blockquote>\n<p>" + html.EscapeString(footer) + "</p>\n"
	return mail.Message{
		To:      f.ReplyEmail.String,
		Subject: i18n.T(ctx, "mail.feedback_reply.subject", f.Ref),
		Text:    text,
		HTML:    htmlBody,
		ReplyTo: replyTo,
	}, nil
}
