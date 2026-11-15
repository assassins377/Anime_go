package migtest

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"goanime/internal/feedback"
	"goanime/internal/i18n"
	"goanime/internal/mail"
	"goanime/internal/manage"
)

// Обратная связь под ролью приложения (00020, ADR 0019): приём, лимит, номер, права, журнал.
func TestFeedbackAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, admin, who := m.ctx, m.app, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	fs := feedback.Service{DB: m.app.DB}
	in := feedback.Input{Category: "bug", Subject: "Плеер не открывает серию", Body: "После входа серия 1 показывает оболочку без потока.", Email: " R@Example.com "}

	var bad feedback.Invalid
	if _, err := fs.Submit(ctx, feedback.Input{Category: "admin", Subject: "x", Body: "y"}, 0, "192.0.2.1"); !errors.As(err, &bad) || len(bad) != 3 {
		t.Fatalf("неверная форма: %v %v", err, bad)
	}
	ref, err := fs.Submit(ctx, in, 0, "192.0.2.1")
	if err != nil || !regexp.MustCompile(`^FB-[0-9A-HJKMNP-TV-Z]{8}$`).MatchString(ref) {
		t.Fatalf("приём: %q %v", ref, err)
	}
	var email, state string
	var viewerNull bool
	var id int64
	if err := m.owner.QueryRow(ctx, `SELECT id, reply_email, state, viewer_id IS NULL FROM feedback_messages WHERE ref = $1`, ref).Scan(&id, &email, &state, &viewerNull); err != nil ||
		email != "r@example.com" || state != "new" || !viewerNull {
		t.Fatalf("сохранено: %q %q %v %v", email, state, viewerNull, err)
	}
	// Номера не порядковые и не повторяются.
	seen := map[string]bool{ref: true}
	for i := 0; i < 4; i++ {
		r, err := fs.Submit(ctx, in, 0, "192.0.2.1")
		if err != nil || seen[r] {
			t.Fatalf("отправка %d: %q %v", i, r, err)
		}
		seen[r] = true
	}
	// Лимит с адреса: 5 за окно, шестая — отказ; с другого адреса — проходит.
	if _, err := fs.Submit(ctx, in, 0, "192.0.2.1"); !errors.Is(err, feedback.ErrThrottled) {
		t.Fatalf("лимит: %v", err)
	}
	if _, err := fs.Submit(ctx, in, 0, "192.0.2.2"); err != nil {
		t.Fatalf("другой адрес: %v", err)
	}
	// Роль приложения не удаляет обращения и не правит текст, автора и номер.
	for _, q := range []string{
		`DELETE FROM feedback_messages`,
		`UPDATE feedback_messages SET body = 'x'`,
		`UPDATE feedback_messages SET reply_email = NULL`,
		`UPDATE feedback_messages SET viewer_id = 1`,
		`UPDATE feedback_messages SET ref = 'FB-00000000'`,
		`TRUNCATE feedback_messages`,
	} {
		if _, err := m.app.DB.Exec(ctx, q); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидался отказ, есть %v", q, err)
		}
	}
	// CHECK в БД — вторая линия: неверная категория не проходит и мимо сервиса.
	if _, err := m.app.DB.Exec(ctx, `INSERT INTO feedback_messages (ref, category, subject, body) VALUES ('FB-ZZZZZZZZ', 'admin', 'тема', 'достаточно длинный')`); err == nil {
		t.Fatal("CHECK category")
	}

	// Админка: очередь, фильтры, состояние и заметка с журналом той же транзакцией.
	rows, err := admin.ListFeedback(ctx, "bug", "new", 0, 0)
	if err != nil || len(rows) != 6 || rows[0].ID < rows[1].ID {
		t.Fatalf("очередь: %d %v", len(rows), err)
	}
	if rows, _ := admin.ListFeedback(ctx, "question", "", 0, 0); len(rows) != 0 {
		t.Fatal("фильтр категории")
	}
	if rows, _ := admin.ListFeedback(ctx, "'; DROP TABLE x; --", "zzz", 0, 0); len(rows) != 6 {
		t.Fatal("неизвестный фильтр = все")
	}
	if _, err := admin.Feedback(ctx, 1<<40); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("несуществующее: %v", err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "deleted"); !errors.As(err, new(manage.Invalid)) {
		t.Fatalf("неизвестное состояние: %v", err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "closed"); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "closed"); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повтор: %v", err)
	}
	if err := admin.SetFeedbackNote(ctx, who, id, "  Проверить на Safari  "); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetFeedbackNote(ctx, who, id, strings.Repeat("я", 2001)); !errors.As(err, new(manage.Invalid)) {
		t.Fatalf("длинная заметка: %v", err)
	}
	f, err := admin.Feedback(ctx, id)
	if err != nil || f.State != "closed" || f.Note != "Проверить на Safari" || f.Ref != ref {
		t.Fatalf("карточка: %+v %v", f, err)
	}
	var n int
	var leaked bool
	if err := m.owner.QueryRow(ctx, `SELECT count(*), bool_or(details::text LIKE '%example.com%' OR details::text LIKE '%Safari%' OR details::text LIKE '%оболочку%')
		FROM admin_audit_log WHERE object_type = 'feedback' AND object_id = $1 AND action IN ('feedback.state', 'feedback.note')`, id).Scan(&n, &leaked); err != nil || n != 2 || leaked {
		t.Fatalf("журнал: %d leaked=%v %v", n, leaked, err)
	}
}

type recMail struct {
	err  error
	last mail.Message
	n    int
}

func (r *recMail) Send(_ context.Context, m mail.Message) error {
	r.n++
	r.last = m
	return r.err
}

func TestFeedbackRepliesAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, admin, who := m.ctx, m.app, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	if err := m.owner.QueryRow(ctx, `INSERT INTO admin_users (username, password_hash) VALUES ('fbreply', '$argon2id$test') RETURNING id`).Scan(&who.ID); err != nil {
		t.Fatal(err)
	}
	who.Name = "fbreply"
	snd := &recMail{}
	admin.Mail, admin.ContactEmail = snd, "lainlinux@lainlinux.ru"
	fs := feedback.Service{DB: m.app.DB}

	en := i18n.With(ctx, i18n.EN, "/")
	ref, err := fs.Submit(en, feedback.Input{Category: "bug", Subject: "Player is broken here", Body: "The episode page shows a shell without a stream.", Email: " Viewer@Example.com "}, 0, "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	var loc, state, email string
	if err := m.owner.QueryRow(ctx, `SELECT id, locale, state, reply_email FROM feedback_messages WHERE ref = $1`, ref).Scan(&id, &loc, &state, &email); err != nil || loc != "en" || state != "new" || email != "viewer@example.com" {
		t.Fatalf("locale: %q %q %q %v", loc, state, email, err)
	}

	if err := admin.ReplyFeedback(ctx, who, id, "<b>We'll check</b> this."); err != nil {
		t.Fatal(err)
	}
	f, err := admin.Feedback(ctx, id)
	if err != nil || f.State != "answered" {
		t.Fatalf("после ответа: %+v %v", f, err)
	}
	reps, err := admin.ListFeedbackReplies(ctx, id)
	if err != nil || len(reps) != 1 || reps[0].Author != "fbreply" || reps[0].Body != "<b>We'll check</b> this." {
		t.Fatalf("история: %+v %v", reps, err)
	}
	if snd.n != 1 || snd.last.To != "viewer@example.com" || snd.last.ReplyTo != "lainlinux@lainlinux.ru" || !strings.Contains(snd.last.Subject, "FB-") || !strings.Contains(snd.last.Subject, "Reply") {
		t.Fatalf("письмо: %+v n=%d", snd.last, snd.n)
	}
	if !strings.Contains(snd.last.Text, "The episode page") || !strings.Contains(snd.last.Text, "> ") {
		t.Fatal("нет цитаты в тексте")
	}
	if !strings.Contains(snd.last.HTML, "&lt;b&gt;") || !strings.Contains(snd.last.HTML, "&lt;/b&gt;") || strings.Contains(snd.last.HTML, "<b>") {
		t.Fatalf("HTML не экранирован: %s", snd.last.HTML)
	}
	if strings.Contains(snd.last.Subject, "\r") || strings.Contains(snd.last.Subject, "\n") {
		t.Fatal("CR/LF в теме")
	}

	// Ошибка почты — состояние new, строки ответа нет (новое обращение).
	ref2, err := fs.Submit(ctx, feedback.Input{Category: "question", Subject: "Когда серия", Body: "Достаточно длинный текст вопроса."}, 0, "198.51.100.10")
	if err != nil {
		t.Fatal(err)
	}
	var id2 int64
	if err := m.owner.QueryRow(ctx, `SELECT id FROM feedback_messages WHERE ref = $1`, ref2).Scan(&id2); err != nil {
		t.Fatal(err)
	}
	// Без адреса.
	if err := admin.ReplyFeedback(ctx, who, id2, "Ответ не должен уйти."); !errors.Is(err, manage.ErrReplyNoEmail) {
		t.Fatalf("без почты: %v", err)
	}
	f2, _ := admin.Feedback(ctx, id2)
	if f2.State != "new" {
		t.Fatalf("состояние без почты: %s", f2.State)
	}

	ref3, err := fs.Submit(ctx, feedback.Input{Category: "other", Subject: "Ещё одно", Body: "Достаточно длинный текст обращения.", Email: "other@example.com"}, 0, "198.51.100.11")
	if err != nil {
		t.Fatal(err)
	}
	var id3 int64
	if err := m.owner.QueryRow(ctx, `SELECT id FROM feedback_messages WHERE ref = $1`, ref3).Scan(&id3); err != nil {
		t.Fatal(err)
	}
	fail := &recMail{err: &mail.SendError{Stage: "data", Msg: "connection reset"}}
	admin.Mail = fail
	if err := admin.ReplyFeedback(ctx, who, id3, "Письмо не уйдёт."); err == nil {
		t.Fatal("ждали ошибку почты")
	}
	f3, _ := admin.Feedback(ctx, id3)
	if f3.State != "new" {
		t.Fatalf("после ошибки почты: %s", f3.State)
	}
	if reps, _ := admin.ListFeedbackReplies(ctx, id3); len(reps) != 0 {
		t.Fatalf("ответ сохранился после ошибки: %d", len(reps))
	}

	if err := admin.SetFeedbackState(ctx, who, id3, "closed"); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetFeedbackState(ctx, who, id3, "new"); err != nil {
		t.Fatal(err)
	}
	f3, _ = admin.Feedback(ctx, id3)
	if f3.State != "new" {
		t.Fatalf("открыть снова: %s", f3.State)
	}

	// Журнал без адреса и тела.
	var n int
	var leaked bool
	if err := m.owner.QueryRow(ctx, `SELECT count(*), bool_or(details::text LIKE '%example.com%' OR details::text LIKE '%check%' OR details::text LIKE '%уйдёт%' OR details::text LIKE '%episode%')
		FROM admin_audit_log WHERE object_type = 'feedback' AND action = 'feedback.reply'`).Scan(&n, &leaked); err != nil || n != 1 || leaked {
		t.Fatalf("журнал ответа: %d leaked=%v %v", n, leaked, err)
	}

	// Роль приложения не меняет locale и не удаляет ответы.
	for _, q := range []string{
		`UPDATE feedback_messages SET locale = 'en'`,
		`DELETE FROM feedback_replies`,
		`UPDATE feedback_replies SET body = 'x'`,
		`TRUNCATE feedback_replies`,
	} {
		if _, err := m.app.DB.Exec(ctx, q); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидался отказ, есть %v", q, err)
		}
	}

	// Keyset: 51 обращение одной категории, страница 50, after возвращает более новые.
	for i := 0; i < 51; i++ {
		if _, err := m.owner.Exec(ctx, `INSERT INTO feedback_messages (ref, category, subject, body, state)
			VALUES ($1, 'suggestion', 'Тема для страницы очереди', 'Достаточно длинный текст обращения.', 'new')`, feedback.NewRef()); err != nil {
			t.Fatalf("засев %d: %v", i, err)
		}
	}
	page1, err := admin.ListFeedback(ctx, "suggestion", "new", 0, 0)
	if err != nil || len(page1) != manage.FeedbackPageSize {
		t.Fatalf("страница 1: %d %v", len(page1), err)
	}
	page2, err := admin.ListFeedback(ctx, "suggestion", "new", page1[len(page1)-1].ID, 0)
	if err != nil || len(page2) == 0 || page2[0].ID >= page1[len(page1)-1].ID {
		t.Fatalf("страница 2: %d %+v %v", len(page2), page2, err)
	}
	back, err := admin.ListFeedback(ctx, "suggestion", "new", 0, page2[0].ID)
	if err != nil || len(back) != manage.FeedbackPageSize || back[0].ID <= page2[0].ID {
		t.Fatalf("назад: %d %+v %v", len(back), back, err)
	}
	if back[len(back)-1].ID != page1[len(page1)-1].ID {
		t.Fatalf("курсор назад: %d vs %d", back[len(back)-1].ID, page1[len(page1)-1].ID)
	}
}
