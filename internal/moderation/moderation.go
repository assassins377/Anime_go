// Package moderation — санкции зрителей, апелляции и очередь жалоб (L4, ADR 0036).
// Проверка активных санкций выполняется всегда, даже если флаг moderation выключен.
package moderation

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/comment"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/logsafe"
	"goanime/internal/manage"
	"goanime/web/view"
)

var (
	ErrNotFound   = errors.New("moderation: не найдено")
	ErrForbidden  = errors.New("moderation: нельзя")
	ErrNoChange   = errors.New("moderation: нет изменений")
	ErrInvalid    = errors.New("moderation: неверные данные")
	ErrAlready    = errors.New("moderation: апелляция уже подана")
	ErrSelfAppeal = errors.New("moderation: нельзя разбирать свою санкцию")
)

// Kind — тип санкции.
const (
	KindLogin    = "login"
	KindComments = "comments"
	KindRatings  = "ratings"
)

// Kinds — допустимые типы санкций.
var Kinds = []string{KindLogin, KindComments, KindRatings}

func KindLabel(k string) string {
	switch k {
	case KindLogin:
		return "Вход"
	case KindComments:
		return "Комментарии"
	case KindRatings:
		return "Оценки"
	default:
		return k
	}
}

func validKind(k string) bool {
	for _, x := range Kinds {
		if x == k {
			return true
		}
	}
	return false
}

// Service — операции модерации.
type Service struct {
	DB manage.DB
	// NotifyDecisions — уведомления на сайте о санкциях и решениях по апелляциям
	// (ADR 0096, флаг in_app_notifications). Запись best-effort после успешной транзакции.
	NotifyDecisions bool
}

func (s Service) q() *db.Queries { return db.New(s.DB) }

func (s Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	return manage.RunTx(ctx, s.DB, f)
}

// Active — действующие санкции зрителя (не отозванные, в сроке).
func (s Service) Active(ctx context.Context, viewerID int64) ([]view.SanctionNotice, error) {
	if viewerID <= 0 {
		return nil, nil
	}
	rows, err := s.q().ListActiveViewerSanctions(ctx, viewerID)
	if err != nil {
		return nil, err
	}
	var out []view.SanctionNotice
	for _, r := range rows {
		n := noticeFrom(ctx, r.ID, r.Kind, r.Reason, r.StartsAt.Time, r.EndsAt)
		n.AppealURL = fmt.Sprintf("/account/appeals/%d", r.ID)
		if _, err := s.q().GetSanctionAppealBySanction(ctx, r.ID); err == nil {
			n.CanAppeal = false
		} else if errors.Is(err, pgx.ErrNoRows) {
			n.CanAppeal = true
		} else {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

// Has — есть ли активная санкция данного типа.
func (s Service) Has(ctx context.Context, viewerID int64, kind string) (bool, error) {
	if viewerID <= 0 {
		return false, nil
	}
	return s.q().HasActiveViewerSanction(ctx, db.HasActiveViewerSanctionParams{ViewerID: viewerID, Kind: kind})
}

// LoginBlock — активный запрет входа: причина и дата окончания (zero Time — бессрочно).
func (s Service) LoginBlock(ctx context.Context, viewerID int64) (reason string, until time.Time, ok bool, err error) {
	rows, err := s.Active(ctx, viewerID)
	if err != nil {
		return "", time.Time{}, false, err
	}
	for _, n := range rows {
		if n.Kind == KindLogin {
			return n.Reason, n.Until, true, nil
		}
	}
	return "", time.Time{}, false, nil
}

// Issue — вынести санкцию. Бессрочная и любой запрет входа требуют, чтобы вызывающий уже прошёл reauth
// (HTTP слой); здесь permanent=true помечается ends_at = NULL. Повторный запрет входа отзывает сессии зрителя.
func (s Service) Issue(ctx context.Context, a manage.Actor, viewerID int64, kind, reason string, until *time.Time) (int64, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return 0, err
	}
	if !validKind(kind) {
		return 0, comment.Invalid{"kind": "Выберите тип ограничения."}
	}
	if viewerID <= 0 {
		return 0, ErrInvalid
	}
	var ends pgtype.Timestamptz
	if until != nil {
		if !until.After(time.Now().Add(-time.Minute)) {
			return 0, comment.Invalid{"until": "Укажите будущую дату окончания или оставьте бессрочно."}
		}
		ends = pgtype.Timestamptz{Time: until.UTC(), Valid: true}
	}
	card, err := s.q().GetViewerModerationCard(ctx, viewerID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	_ = card
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		row, err := q.InsertViewerSanction(ctx, db.InsertViewerSanctionParams{
			ViewerID: viewerID, Kind: kind, Reason: reason, EndsAt: ends,
			IssuedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0},
		})
		if err != nil {
			return err
		}
		id = row.ID
		if kind == KindLogin {
			if _, err := q.RevokeViewerSessions(ctx, viewerID); err != nil {
				return err
			}
		}
		det := map[string]any{"kind": kind, "viewer_id": viewerID}
		if ends.Valid {
			det["ends_at"] = ends.Time.UTC().Format(time.RFC3339)
		} else {
			det["permanent"] = true
		}
		return manage.Audit(ctx, q, a, "sanction.issue", "viewer_sanction", id, det)
	})
	if err == nil {
		s.notifySanction(ctx, id, "moderation_sanction")
	}
	return id, err
}

// notifySanction — уведомление зрителю о вынесенной или снятой санкции (ADR 0096).
func (s Service) notifySanction(ctx context.Context, id int64, kind string) {
	if !s.NotifyDecisions {
		return
	}
	if _, err := s.q().InsertSanctionNotification(ctx, db.InsertSanctionNotificationParams{Kind: kind, SanctionID: id}); err != nil {
		slog.Error("уведомление о решении модерации", "err", logsafe.Scrub(err.Error()))
	}
}

// Revoke — снять санкцию (вручную или после удовлетворения апелляции).
func (s Service) Revoke(ctx context.Context, a manage.Actor, id int64, why string) error {
	why = strings.TrimSpace(why)
	if utf8.RuneCountInString(why) > 2000 {
		return comment.Invalid{"note": "Пояснение: не больше 2000 символов."}
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		n, err := q.RevokeViewerSanction(ctx, db.RevokeViewerSanctionParams{
			ID: id, RevokedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, RevokeReason: why,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return manage.Audit(ctx, q, a, "sanction.revoke", "viewer_sanction", id, map[string]any{"note": why})
	})
	if err == nil {
		s.notifySanction(ctx, id, "moderation_sanction_revoked")
	}
	return err
}

// ListSanctions — очередь/список санкций без почты зрителя.
func (s Service) ListSanctions(ctx context.Context, viewerID int64, onlyActive bool, before, after int64) ([]db.ListViewerSanctionsRow, error) {
	before, after = clampCursor(before, after)
	rows, err := s.q().ListViewerSanctions(ctx, db.ListViewerSanctionsParams{
		ViewerID: viewerID, OnlyActive: onlyActive, Before: before, After: after, Lim: int32(manage.PageSize),
	})
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, err
}

// Sanction — карточка санкции без почты.
func (s Service) Sanction(ctx context.Context, id int64) (db.GetViewerSanctionRow, error) {
	r, err := s.q().GetViewerSanction(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.GetViewerSanctionRow{}, ErrNotFound
		}
		return db.GetViewerSanctionRow{}, err
	}
	return r, nil
}

// ViewerCard — карточка зрителя для формы санкции (без почты).
func (s Service) ViewerCard(ctx context.Context, id int64) (db.GetViewerModerationCardRow, error) {
	r, err := s.q().GetViewerModerationCard(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.GetViewerModerationCardRow{}, ErrNotFound
		}
		return db.GetViewerModerationCardRow{}, err
	}
	return r, nil
}

// Appeal — зритель подаёт одну апелляцию на санкцию.
func (s Service) Appeal(ctx context.Context, viewerID, sanctionID int64, body string) (int64, error) {
	if viewerID <= 0 {
		return 0, ErrForbidden
	}
	body, err := comment.Clean(ctx, body)
	if err != nil {
		return 0, err
	}
	san, err := s.q().GetViewerSanction(ctx, sanctionID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if san.ViewerID != viewerID || san.RevokedAt.Valid {
		return 0, ErrNotFound
	}
	_, err = s.q().GetSanctionAppealBySanction(ctx, sanctionID)
	if err == nil {
		return 0, ErrAlready
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	row, err := s.q().InsertSanctionAppeal(ctx, db.InsertSanctionAppealParams{
		SanctionID: sanctionID, ViewerID: viewerID, Body: body,
	})
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}

// ListAppeals — очередь апелляций.
func (s Service) ListAppeals(ctx context.Context, status string, before, after int64) ([]db.ListSanctionAppealsRow, error) {
	switch status {
	case "", "open", "approved", "rejected":
	default:
		status = ""
	}
	before, after = clampCursor(before, after)
	rows, err := s.q().ListSanctionAppeals(ctx, db.ListSanctionAppealsParams{Status: status, Before: before, After: after, Lim: int32(manage.PageSize)})
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, err
}

// AppealByID — карточка апелляции.
func (s Service) AppealByID(ctx context.Context, id int64) (db.GetSanctionAppealRow, error) {
	r, err := s.q().GetSanctionAppeal(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.GetSanctionAppealRow{}, ErrNotFound
		}
		return db.GetSanctionAppealRow{}, err
	}
	return r, nil
}

// DecideAppeal — удовлетворить (снимает санкцию) или отклонить. Модератор не разбирает санкцию, которую сам вынес;
// Admin может (чтобы единственный администратор не блокировал очередь).
func (s Service) DecideAppeal(ctx context.Context, a manage.Actor, role string, appealID int64, approve bool, note string) error {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 2000 {
		return comment.Invalid{"note": "Заметка: не больше 2000 символов."}
	}
	if !approve && note == "" {
		return comment.Invalid{"note": "Укажите причину отклонения."}
	}
	status := "rejected"
	if approve {
		status = "approved"
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		ap, err := q.GetSanctionAppeal(ctx, appealID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if ap.Status != "open" {
			return ErrNoChange
		}
		if ap.IssuedBy.Valid && ap.IssuedBy.Int64 == a.ID && role != "admin" {
			return ErrSelfAppeal
		}
		n, err := q.DecideSanctionAppeal(ctx, db.DecideSanctionAppealParams{
			ID: appealID, Status: status, DecidedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Note: note,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		if approve {
			if _, err := q.RevokeViewerSanction(ctx, db.RevokeViewerSanctionParams{
				ID: ap.SanctionID, RevokedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, RevokeReason: "апелляция удовлетворена",
			}); err != nil {
				return err
			}
		}
		return manage.Audit(ctx, q, a, "appeal."+status, "sanction_appeal", appealID, map[string]any{
			"sanction_id": ap.SanctionID, "note": note,
		})
	})
	if err == nil && s.NotifyDecisions {
		// Удовлетворённая апелляция снимает санкцию, но зрителю приходит одно уведомление — о решении.
		if _, nerr := s.q().InsertAppealDecisionNotification(ctx, appealID); nerr != nil {
			slog.Error("уведомление о решении по апелляции", "err", logsafe.Scrub(nerr.Error()))
		}
	}
	return err
}

// ListReports — очередь жалоб.
func (s Service) ListReports(ctx context.Context, status string, before, after int64) ([]db.ListCommentReportsRow, error) {
	switch status {
	case "", "open", "resolved", "rejected":
	default:
		status = ""
	}
	before, after = clampCursor(before, after)
	rows, err := s.q().ListCommentReports(ctx, db.ListCommentReportsParams{Status: status, Before: before, After: after, Lim: int32(manage.PageSize)})
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, err
}

// Report — карточка жалобы.
func (s Service) Report(ctx context.Context, id int64) (db.GetCommentReportRow, error) {
	r, err := s.q().GetCommentReport(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return db.GetCommentReportRow{}, ErrNotFound
		}
		return db.GetCommentReportRow{}, err
	}
	return r, nil
}

// HandleReport — закрыть жалобу (resolved или rejected).
func (s Service) HandleReport(ctx context.Context, a manage.Actor, id int64, resolve bool, note string) error {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 2000 {
		return comment.Invalid{"note": "Заметка: не больше 2000 символов."}
	}
	st := "rejected"
	if resolve {
		st = "resolved"
	}
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.ResolveCommentReport(ctx, db.ResolveCommentReportParams{
			ID: id, Status: st, HandledBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Note: note,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return manage.Audit(ctx, q, a, "report."+st, "comment_report", id, map[string]any{"note": note})
	})
}

// HideEpisodeComment / Unhide / Delete — модерация комментария к серии.
func (s Service) HideEpisodeComment(ctx context.Context, a manage.Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminHideEpisodeComment(ctx, db.AdminHideEpisodeCommentParams{ID: id, HiddenBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return manage.Audit(ctx, q, a, "episode_comment.hide", "episode_comment", id, map[string]any{})
	})
}

func (s Service) UnhideEpisodeComment(ctx context.Context, a manage.Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminUnhideEpisodeComment(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return manage.Audit(ctx, q, a, "episode_comment.unhide", "episode_comment", id, map[string]any{})
	})
}

func (s Service) DeleteEpisodeComment(ctx context.Context, a manage.Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminDeleteEpisodeComment(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return manage.Audit(ctx, q, a, "episode_comment.delete", "episode_comment", id, map[string]any{})
	})
}

// ListEpisodeComments — очередь комментариев к сериям.
func (s Service) ListEpisodeComments(ctx context.Context, filter string, before, after int64) ([]db.AdminListEpisodeCommentsRow, error) {
	switch filter {
	case "", "reported", "hidden", "deleted", "visible":
	default:
		filter = ""
	}
	before, after = clampCursor(before, after)
	rows, err := s.q().AdminListEpisodeComments(ctx, db.AdminListEpisodeCommentsParams{Filter: filter, Before: before, After: after, Lim: int32(manage.PageSize)})
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, err
}

func clampCursor(before, after int64) (int64, int64) {
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	if after > 0 {
		before = 0
	}
	return before, after
}

func noticeFrom(ctx context.Context, id int64, kind, reason string, start time.Time, ends pgtype.Timestamptz) view.SanctionNotice {
	n := view.SanctionNotice{ID: id, Kind: kind, KindLabel: i18n.T(ctx, "sanction.kind."+kind), Reason: reason, Since: comment.FormatDate(start)}
	if n.KindLabel == "sanction.kind."+kind {
		n.KindLabel = KindLabel(kind)
	}
	if ends.Valid {
		n.Until = ends.Time
		n.UntilText = FormatUntil(ends.Time)
	} else {
		n.UntilText = i18n.T(ctx, "sanction.indefinite")
	}
	return n
}

// FormatUntil — дата и время окончания по UTC.
func FormatUntil(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%s, %02d:%02d UTC", comment.FormatDate(t), t.Hour(), t.Minute())
}

func cleanReason(s string) (string, error) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < 3 || n > 2000 {
		return "", comment.Invalid{"reason": "Причина: от 3 до 2000 символов."}
	}
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", comment.Invalid{"reason": "Проверьте причину."}
	}
	return s, nil
}
