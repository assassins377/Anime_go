// Package comment — комментарии к сериям и общие правила текста/жалоб (L4, ADR 0036).
package comment

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/logsafe"
	"goanime/web/view"
)

var (
	ErrNotFound    = errors.New("comment: не найдено")
	ErrThrottled   = errors.New("comment: слишком много попыток")
	ErrForbidden   = errors.New("comment: нельзя")
	ErrInvalid     = errors.New("comment: неверные данные")
	ErrEditExpired = errors.New("comment: срок правки истёк")
	ErrParent      = errors.New("comment: ответ невозможен")
	ErrMuted       = errors.New("comment: комментарии ограничены")
	ErrDuplicate   = errors.New("comment: жалоба уже есть")
)

// Invalid — ошибки полей формы.
type Invalid map[string]string

func (v Invalid) Error() string { return "comment: неверные поля" }

const (
	Min        = 3
	Max        = 2000
	Window     = 15 * 60 // секунд
	Limit      = 5
	EditWindow = 15 * time.Minute
	DetailsMax = 500
)

// Reasons — допустимые причины жалобы.
var Reasons = []string{"spam", "abuse", "spoiler", "other"}

// ReasonLabel — подпись причины для очереди и формы.
func ReasonLabel(r string) string {
	switch r {
	case "spam":
		return "Спам"
	case "abuse":
		return "Оскорбления"
	case "spoiler":
		return "Спойлер"
	case "other":
		return "Другое"
	default:
		return r
	}
}

func validReason(s string) bool {
	for _, r := range Reasons {
		if r == s {
			return true
		}
	}
	return false
}

// Service — публичные комментарии к сериям.
type Service struct {
	DB interface{ db.DBTX }
	// Muted — активна ли санкция «комментарии» у зрителя (nil — не проверять).
	Muted func(ctx context.Context, viewerID int64) (bool, error)
	// NotifyReplies — уведомления на сайте об ответах (ADR 0096, флаг in_app_notifications).
	NotifyReplies bool
	// RespectMutes — не уведомлять автора, скрывшего отвечающего (флаг user_mute).
	RespectMutes bool
}

func (s Service) q() *db.Queries { return db.New(s.DB) }

func (s Service) muted(ctx context.Context, userID int64) error {
	if s.Muted == nil || userID <= 0 {
		return nil
	}
	ok, err := s.Muted(ctx, userID)
	if err != nil {
		return err
	}
	if ok {
		return ErrMuted
	}
	return nil
}

func (s Service) throttle(ctx context.Context, key string) error {
	n, err := s.q().ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: key, WindowSecs: float64(Window)})
	if err != nil {
		return fmt.Errorf("comment: throttle: %w", err)
	}
	if n > int32(Limit) {
		return ErrThrottled
	}
	return nil
}

func (s Service) visibleEpisode(ctx context.Context, slug string, number int, country string) (db.GetEpisodeForCommentsRow, error) {
	row, err := s.q().GetEpisodeForComments(ctx, db.GetEpisodeForCommentsParams{Slug: slug, Number: int32(number), Country: country})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.GetEpisodeForCommentsRow{}, ErrNotFound
		}
		return db.GetEpisodeForCommentsRow{}, err
	}
	return row, nil
}

// Thread — комментарии серии, если у зрителя есть права на просмотр; иначе ErrNotFound.
func (s Service) Thread(ctx context.Context, slug string, number, userID int64, country string) (view.CommentThread, error) {
	var t view.CommentThread
	ep, err := s.visibleEpisode(ctx, slug, int(number), country)
	if err != nil {
		return t, err
	}
	t.Allowed = true
	t.EpisodeID = ep.ID
	t.AnimeSlug = ep.AnimeSlug
	t.Number = int(ep.Number)
	cs, err := s.q().ListEpisodeComments(ctx, ep.ID)
	if err != nil {
		return t, err
	}
	for _, c := range cs {
		item := view.Comment{
			ID:       c.ID,
			ParentID: c.ParentID.Int64,
			Body:     c.Body,
			Author:   Author(c.Nickname, c.ViewerID),
			Date:     FormatDate(c.CreatedAt.Time),
			Edited:   c.EditedAt.Valid,
			Own:      userID > 0 && c.ViewerID.Valid && c.ViewerID.Int64 == userID,
			Editable: userID > 0 && c.ViewerID.Valid && c.ViewerID.Int64 == userID && time.Since(c.CreatedAt.Time) <= EditWindow,
			AuthorID: c.ViewerID.Int64,
		}
		t.Comments = append(t.Comments, item)
	}
	return t, nil
}

// Add — комментарий или ответ одного уровня.
func (s Service) Add(ctx context.Context, slug string, number, userID int64, country, body string, parentID int64) (int64, error) {
	if userID <= 0 {
		return 0, ErrForbidden
	}
	if err := s.muted(ctx, userID); err != nil {
		return 0, err
	}
	body, err := Clean(ctx, body)
	if err != nil {
		return 0, err
	}
	ep, err := s.visibleEpisode(ctx, slug, int(number), country)
	if err != nil {
		return 0, err
	}
	if err := s.throttle(ctx, "ec:"+fmt.Sprintf("%d", userID)); err != nil {
		return 0, err
	}
	var parent pgtype.Int8
	if parentID > 0 {
		p, err := s.q().GetEpisodeComment(ctx, parentID)
		if err != nil || p.EpisodeID != ep.ID || p.HiddenAt.Valid || p.DeletedAt.Valid || p.ParentID.Valid {
			return 0, ErrParent
		}
		parent = pgtype.Int8{Int64: parentID, Valid: true}
	}
	row, err := s.q().InsertEpisodeComment(ctx, db.InsertEpisodeCommentParams{
		EpisodeID: ep.ID, ViewerID: pgtype.Int8{Int64: userID, Valid: true}, ParentID: parent, Body: body,
	})
	if err != nil {
		return 0, err
	}
	if parent.Valid && s.NotifyReplies {
		// Best-effort: сбой уведомления не отменяет сохранённый ответ (ADR 0096).
		if _, err := s.q().InsertEpisodeCommentReplyNotification(ctx, db.InsertEpisodeCommentReplyNotificationParams{
			ReplyID: row.ID, RespectMute: s.RespectMutes,
		}); err != nil {
			slog.Error("уведомление об ответе на комментарий к серии", "err", logsafe.Scrub(err.Error()))
		}
	}
	return row.ID, nil
}

// Edit — правка своего комментария в течение 15 минут.
func (s Service) Edit(ctx context.Context, slug string, number, userID, commentID int64, country, body string) error {
	if userID <= 0 {
		return ErrForbidden
	}
	if err := s.muted(ctx, userID); err != nil {
		return err
	}
	body, err := Clean(ctx, body)
	if err != nil {
		return err
	}
	ep, err := s.visibleEpisode(ctx, slug, int(number), country)
	if err != nil {
		return err
	}
	c, err := s.q().GetEpisodeComment(ctx, commentID)
	if err != nil || c.EpisodeID != ep.ID {
		return ErrNotFound
	}
	n, err := s.q().UpdateEpisodeCommentBody(ctx, db.UpdateEpisodeCommentBodyParams{ID: commentID, Body: body, ViewerID: pgtype.Int8{Int64: userID, Valid: true}})
	if err != nil {
		return err
	}
	if n == 0 {
		if !c.ViewerID.Valid || c.ViewerID.Int64 != userID || c.HiddenAt.Valid || c.DeletedAt.Valid {
			return ErrForbidden
		}
		return ErrEditExpired
	}
	return nil
}

// DeleteOwn — мягкое удаление своего комментария (и после 15 минут тоже можно убрать свой текст).
func (s Service) DeleteOwn(ctx context.Context, slug string, number, userID, commentID int64, country string) error {
	if userID <= 0 {
		return ErrForbidden
	}
	ep, err := s.visibleEpisode(ctx, slug, int(number), country)
	if err != nil {
		return err
	}
	c, err := s.q().GetEpisodeComment(ctx, commentID)
	if err != nil || c.EpisodeID != ep.ID {
		return ErrNotFound
	}
	n, err := s.q().SoftDeleteOwnEpisodeComment(ctx, db.SoftDeleteOwnEpisodeCommentParams{ID: commentID, ViewerID: pgtype.Int8{Int64: userID, Valid: true}})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrForbidden
	}
	return nil
}

// Report — жалоба на чужой комментарий к серии.
func (s Service) Report(ctx context.Context, slug string, number, userID, commentID int64, country, reason, details string) error {
	if userID <= 0 {
		return ErrForbidden
	}
	ep, err := s.visibleEpisode(ctx, slug, int(number), country)
	if err != nil {
		return err
	}
	c, err := s.q().GetEpisodeComment(ctx, commentID)
	if err != nil || c.EpisodeID != ep.ID || c.HiddenAt.Valid || c.DeletedAt.Valid {
		return ErrNotFound
	}
	if c.ViewerID.Valid && c.ViewerID.Int64 == userID {
		return ErrForbidden
	}
	return FileReport(ctx, s.q(), userID, "episode_comment", commentID, reason, details)
}

// FileReport — запись жалобы (серия или статья). Одна открытая жалоба на цель от одного зрителя.
func FileReport(ctx context.Context, q *db.Queries, userID int64, kind string, targetID int64, reason, details string) error {
	if !validReason(reason) {
		return Invalid{"reason": i18n.T(ctx, "error.report_reason")}
	}
	details = strings.TrimSpace(details)
	if utf8.RuneCountInString(details) > DetailsMax {
		return Invalid{"details": i18n.T(ctx, "error.report_details", DetailsMax)}
	}
	if err := throttleReport(ctx, q, userID); err != nil {
		return err
	}
	_, err := q.GetOpenCommentReport(ctx, db.GetOpenCommentReportParams{
		ReporterID: pgtype.Int8{Int64: userID, Valid: true}, TargetKind: kind, TargetID: targetID,
	})
	if err == nil {
		return ErrDuplicate
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_, err = q.InsertCommentReport(ctx, db.InsertCommentReportParams{
		TargetKind: kind, TargetID: targetID, ReporterID: pgtype.Int8{Int64: userID, Valid: true}, Reason: reason, Details: details,
	})
	return err
}

func throttleReport(ctx context.Context, q *db.Queries, userID int64) error {
	n, err := q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: "cr:" + fmt.Sprintf("%d", userID), WindowSecs: float64(Window)})
	if err != nil {
		return fmt.Errorf("comment: throttle: %w", err)
	}
	if n > int32(Limit) {
		return ErrThrottled
	}
	return nil
}

// Clean — нормализация и проверка длины текста комментария или апелляции.
func Clean(ctx context.Context, s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSpace(s)
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", Invalid{"body": i18n.T(ctx, "error.comment_body")}
	}
	for _, r := range s {
		if r < 32 && r != '\n' && r != '\t' {
			return "", Invalid{"body": i18n.T(ctx, "error.comment_body")}
		}
	}
	n := utf8.RuneCountInString(s)
	if n < Min || n > Max {
		return "", Invalid{"body": i18n.T(ctx, "error.comment_body_len", Min, Max)}
	}
	return s, nil
}

// Author — публичное имя без почты: ник, иначе «Зритель».
func Author(nick string, id pgtype.Int8) string {
	nick = strings.TrimSpace(nick)
	if nick != "" {
		return nick
	}
	if id.Valid {
		return "Зритель"
	}
	return "Удалённый аккаунт"
}

var ruMonths = []string{"", "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}

// FormatDate — дата по UTC, как «2 марта 2026».
func FormatDate(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%d %s %d", t.Day(), ruMonths[t.Month()], t.Year())
}
