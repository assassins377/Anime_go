// Package notify — подписка на тайтл и письма о новых сериях (ADR 0052).
package notify

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/logsafe"
	"goanime/internal/mail"
	"goanime/internal/manage"
	"goanime/web/view"
)

// DB — пул с транзакциями.
type DB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Service — подписки и очередь писем.
type Service struct {
	DB      DB
	Mail    mail.Sender
	BaseURL string
	// MinInterval — пауза между отправками (по умолчанию 1 с, чтобы не перегружать SMTP).
	MinInterval time.Duration
	// EmailOff — отключить почтовую рассылку (когда episode_notifications выключен, а in_app_notifications включён).
	EmailOff bool
	// InAppOn — включить постановку уведомлений на сайте (флаг in_app_notifications, ADR 0092).
	InAppOn bool
	// Now / Sleep — для тестов (иначе time.Now / time.Sleep).
	Now   func() time.Time
	Sleep func(time.Duration)

	mu   sync.Mutex
	last time.Time
}

const (
	maxAttempts      = 8
	pollIdle         = 2 * time.Second
	fanoutLimit      = 20
	maxErrLen        = 500
	unsubPath        = "/account/notifications/unsubscribe"
	auditActor       = "notify-worker"
	auditAction      = "episode.notify"
	auditInAppAction = "episode.notify_inapp"
)

// ErrNotFound — тайтл не опубликован или slug неверен.
var ErrNotFound = errors.New("notify: не найдено")

func (s *Service) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) pause(d time.Duration) {
	if d <= 0 {
		return
	}
	if s.Sleep != nil {
		s.Sleep(d)
		return
	}
	time.Sleep(d)
}

// RecordRelease фиксирует, что серия стала (или станет) видна публике. Идемпотентно по серии.
func (s *Service) RecordRelease(ctx context.Context, q *db.Queries, episodeID int64) error {
	if q == nil {
		q = db.New(s.DB)
	}
	return q.RecordEpisodeRelease(ctx, episodeID)
}

// ToggleFollow переключает подписку на опубликованный тайтл.
func (s *Service) ToggleFollow(ctx context.Context, userID int64, slug string) (following bool, err error) {
	q := db.New(s.DB)
	a, err := q.GetPublishedAnimeBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	on, err := q.AnimeFollowed(ctx, db.AnimeFollowedParams{ViewerID: userID, AnimeID: a.ID})
	if err != nil {
		return false, err
	}
	if on {
		_, err = q.UnfollowAnime(ctx, db.UnfollowAnimeParams{ViewerID: userID, AnimeID: a.ID})
		return false, err
	}
	if err := q.FollowAnime(ctx, db.FollowAnimeParams{ViewerID: userID, AnimeID: a.ID}); err != nil {
		return false, err
	}
	return true, nil
}

// Followed сообщает, следит ли зритель за тайтлом.
func (s *Service) Followed(ctx context.Context, userID, animeID int64) (bool, error) {
	return db.New(s.DB).AnimeFollowed(ctx, db.AnimeFollowedParams{ViewerID: userID, AnimeID: animeID})
}

// ListFollows — отслеживаемые тайтлы; название — на языке профиля/интерфейса.
func (s *Service) ListFollows(ctx context.Context, userID int64, lang i18n.Lang) ([]view.AccountFollow, error) {
	rows, err := db.New(s.DB).ListViewerFollows(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]view.AccountFollow, 0, len(rows))
	for _, r := range rows {
		title := r.Title
		if lang == i18n.EN && r.TitleEn != "" {
			title = r.TitleEn
		}
		out = append(out, view.AccountFollow{Slug: r.Slug, Title: title})
	}
	return out, nil
}

// Prefs — общий отказ от писем и подтверждение адреса.
func (s *Service) Prefs(ctx context.Context, userID int64) (optedOut, confirmed bool, err error) {
	p, err := db.New(s.DB).ViewerNotifyPrefs(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, false, nil
		}
		return false, false, err
	}
	return p.OptedOut, p.Confirmed, nil
}

// OptIn снимает общий отказ от писем о сериях.
func (s *Service) OptIn(ctx context.Context, userID int64) error {
	return db.New(s.DB).ClearEpisodeNotifyOptOut(ctx, userID)
}

// Unsubscribe по токену из письма отключает все письма о сериях.
// unfollow — дополнительно снять подписку на тайтл из этого письма.
// ok=false — токен неизвестен (одна страница «недействительна», без перечисления аккаунта).
func (s *Service) Unsubscribe(ctx context.Context, token string, unfollow bool) (ok bool, title, slug string, err error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return false, "", "", nil
	}
	q := db.New(s.DB)
	row, err := q.LookupNotifyUnsub(ctx, auth.HashToken(token))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", "", nil
		}
		return false, "", "", err
	}
	if err := q.OptOutEpisodeNotify(ctx, row.ViewerID); err != nil {
		return false, "", "", err
	}
	if unfollow {
		if _, err := q.UnfollowAnime(ctx, db.UnfollowAnimeParams{ViewerID: row.ViewerID, AnimeID: row.AnimeID}); err != nil {
			return false, "", "", err
		}
	}
	title = row.Title
	if row.TitleEn != "" {
		// язык страницы задаёт вызывающий; сырые поля возвращаем, шаблон выберет.
	}
	return true, title, row.Slug, nil
}

// UnsubLookup — данные для страницы подтверждения отписки (без побочных эффектов).
func (s *Service) UnsubLookup(ctx context.Context, token string, lang i18n.Lang) (ok bool, title, slug string, err error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return false, "", "", nil
	}
	row, err := db.New(s.DB).LookupNotifyUnsub(ctx, auth.HashToken(token))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, "", "", nil
		}
		return false, "", "", err
	}
	title = row.Title
	if lang == i18n.EN && row.TitleEn != "" {
		title = row.TitleEn
	}
	return true, title, row.Slug, nil
}

// FanoutDue ставит в очередь письма по сериям, которые уже видны публике.
func (s *Service) FanoutDue(ctx context.Context) (int, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := db.New(tx)
	due, err := q.DueEpisodeReleases(ctx, fanoutLimit)
	if err != nil {
		return 0, err
	}
	var total int
	for _, r := range due {
		n, err := q.FanoutEpisodeNotify(ctx, r.EpisodeID)
		if err != nil {
			return total, err
		}
		if err := q.MarkReleaseEnqueued(ctx, r.EpisodeID); err != nil {
			return total, err
		}
		if n > 0 {
			if err := manage.Audit(ctx, q, manage.Actor{Name: auditActor}, auditAction, "episode", r.EpisodeID, map[string]any{"queued": n}); err != nil {
				return total, err
			}
		}
		total += int(n)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

// ProcessOne обрабатывает одно задание очереди. did=false — очередь пуста.
func (s *Service) ProcessOne(ctx context.Context) (did bool, err error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	job, err := db.New(tx).ClaimNotifyJob(ctx)
	if err != nil {
		_ = tx.Rollback(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	if err := s.deliver(ctx, job); err != nil {
		return true, err
	}
	return true, nil
}

func (s *Service) deliver(ctx context.Context, job db.ClaimNotifyJobRow) error {
	q := db.New(s.DB)
	if job.Attempts >= maxAttempts {
		return q.FailNotifyJob(ctx, db.FailNotifyJobParams{ID: job.ID, LastError: errText("превышено число попыток")})
	}
	row, err := q.GetNotifyJobMail(ctx, job.ID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return q.FinishNotifyJobSkipped(ctx, db.FinishNotifyJobSkippedParams{ID: job.ID, LastError: errText("задание исчезло")})
		}
		return err
	}
	skip, reason := skipReason(row)
	if skip {
		return q.FinishNotifyJobSkipped(ctx, db.FinishNotifyJobSkippedParams{ID: job.ID, LastError: errText(reason)})
	}
	ok, err := q.EpisodeWatchableWW(ctx, row.EpisodeID)
	if err != nil {
		return err
	}
	if !ok {
		return q.FinishNotifyJobSkipped(ctx, db.FinishNotifyJobSkippedParams{ID: job.ID, LastError: errText("нет прав WW или серия не опубликована")})
	}
	tok, err := newToken()
	if err != nil {
		return err
	}
	msg := composeMail(ctx, s.BaseURL, row, tok)
	s.throttle()
	if s.Mail == nil {
		return s.retryOrFail(ctx, q, job, "почта не настроена")
	}
	if err := s.Mail.Send(ctx, msg); err != nil {
		return s.retryOrFail(ctx, q, job, err.Error())
	}
	return q.FinishNotifyJobSent(ctx, db.FinishNotifyJobSentParams{
		ID: job.ID, UnsubTokenHash: auth.HashToken(tok),
	})
}

func skipReason(row db.GetNotifyJobMailRow) (bool, string) {
	if row.Disabled {
		return true, "учётка заблокирована"
	}
	if !row.Confirmed {
		return true, "адрес не подтверждён"
	}
	if row.OptedOut {
		return true, "отказ от писем"
	}
	if !row.Following {
		return true, "больше не следит"
	}
	if row.EpisodeStatus != db.ContentStatusPublished || row.AnimeStatus != db.ContentStatusPublished {
		return true, "серия или тайтл не опубликованы"
	}
	if !row.PublishedAt.Valid || row.PublishedAt.Time.After(time.Now()) {
		return true, "серия ещё не видна"
	}
	return false, ""
}

func (s *Service) retryOrFail(ctx context.Context, q *db.Queries, job db.ClaimNotifyJobRow, raw string) error {
	msg := clipErr(raw)
	if job.Attempts >= maxAttempts {
		return q.FailNotifyJob(ctx, db.FailNotifyJobParams{ID: job.ID, LastError: errText(msg)})
	}
	run := s.clock().Add(backoff(int(job.Attempts)))
	return q.RetryNotifyJob(ctx, db.RetryNotifyJobParams{
		ID: job.ID, RunAfter: pgtype.Timestamptz{Time: run, Valid: true}, LastError: errText(msg),
	})
}

func (s *Service) throttle() {
	wait := s.MinInterval
	if wait <= 0 {
		wait = time.Second
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	if !s.last.IsZero() {
		if d := wait - now.Sub(s.last); d > 0 {
			s.pause(d)
			now = s.clock()
		}
	}
	s.last = now
}

// FanoutInAppDue создаёт уведомления на сайте по сериям, которые уже видны публике (ADR 0092).
// Не зависит от подтверждения почты и отказа от писем; идемпотентно по dedupe_key.
func (s *Service) FanoutInAppDue(ctx context.Context) (int, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := db.New(tx)
	due, err := q.DueInAppEpisodeReleases(ctx, fanoutLimit)
	if err != nil {
		return 0, err
	}
	var total int
	for _, r := range due {
		n, err := q.FanoutInAppEpisodeNotify(ctx, r.EpisodeID)
		if err != nil {
			return total, err
		}
		if err := q.MarkInAppReleaseEnqueued(ctx, r.EpisodeID); err != nil {
			return total, err
		}
		if n > 0 {
			if err := manage.Audit(ctx, q, manage.Actor{Name: auditActor}, auditInAppAction, "episode", r.EpisodeID, map[string]any{"created": n}); err != nil {
				return total, err
			}
		}
		total += int(n)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return total, nil
}

// UnreadCount — число непрочитанных уведомлений на сайте у зрителя.
func (s *Service) UnreadCount(ctx context.Context, userID int64) (int, error) {
	n, err := db.New(s.DB).CountUnreadNotifications(ctx, userID)
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// ListNotifications — страница уведомлений зрителя (новейшие сверху).
func (s *Service) ListNotifications(ctx context.Context, userID int64, page, perPage int, lang i18n.Lang) ([]view.NotificationItem, bool, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	off := int32((page - 1) * perPage) //nolint:gosec // page ограничен хэндлером
	lim := int32(perPage + 1)          //nolint:gosec // perPage <= 100
	rows, err := db.New(s.DB).ListViewerNotifications(ctx, db.ListViewerNotificationsParams{
		UserID: userID,
		Off:    off,
		Lim:    lim,
	})
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > perPage
	if hasMore {
		rows = rows[:perPage]
	}
	out := make([]view.NotificationItem, 0, len(rows))
	for _, r := range rows {
		title := r.AnimeTitle
		if lang == i18n.EN && r.AnimeTitleEn != "" {
			title = r.AnimeTitleEn
		}
		epTitle := r.EpisodeTitle
		if lang == i18n.EN && r.EpisodeTitleEn != "" {
			epTitle = r.EpisodeTitleEn
		}
		u := "/anime/" + r.AnimeSlug
		if r.EpisodeNumber > 0 {
			u = u + "/episodes/" + strconv.Itoa(int(r.EpisodeNumber))
		}
		switch r.Kind {
		case KindEpisodeCommentReply:
			if r.CommentID.Valid && !r.CommentGone {
				u += "#c" + strconv.FormatInt(r.CommentID.Int64, 10)
			} else {
				u += "#comments-h"
			}
		case KindArticleCommentReply:
			if r.ArticleSlug == "" || r.ArticleStatus != "published" {
				u = ""
			} else {
				u = "/articles/" + r.ArticleSlug
				if r.ArticleCommentID.Valid && !r.ArticleCommentGone {
					u += "#c" + strconv.FormatInt(r.ArticleCommentID.Int64, 10)
				} else {
					u += "#comments-h"
				}
			}
		case KindSanction, KindSanctionRevoked, KindAppealApproved, KindAppealRejected:
			u = "/account"
		}
		if r.Kind == KindEpisodePublished && r.AnimeSlug == "" {
			u = ""
		}
		var when, whenISO string
		if r.CreatedAt.Valid {
			t := r.CreatedAt.Time.UTC()
			when = t.Format("02.01.2006 15:04 UTC")
			whenISO = t.Format(time.RFC3339)
		}
		out = append(out, view.NotificationItem{
			ID:            r.ID,
			Kind:          r.Kind,
			AnimeSlug:     r.AnimeSlug,
			AnimeTitle:    title,
			EpisodeNumber: int(r.EpisodeNumber),
			EpisodeTitle:  epTitle,
			URL:           u,
			Text:          notificationText(i18n.With(ctx, lang, "/"), r.Kind, title, int(r.EpisodeNumber), r.ArticleTitle),
			Read:          r.ReadAt.Valid,
			When:          when,
			WhenISO:       whenISO,
		})
	}
	return out, hasMore, nil
}

// Виды уведомлений на сайте (ADR 0092, ADR 0096).
const (
	KindEpisodePublished    = "episode_published"
	KindEpisodeCommentReply = "episode_comment_reply"
	KindArticleCommentReply = "article_comment_reply"
	KindSanction            = "moderation_sanction"
	KindSanctionRevoked     = "moderation_sanction_revoked"
	KindAppealApproved      = "moderation_appeal_approved"
	KindAppealRejected      = "moderation_appeal_rejected"
)

// notificationText — безопасная подпись без текста комментария и без сведений о модераторе.
func notificationText(ctx context.Context, kind, anime string, ep int, article string) string {
	switch kind {
	case KindEpisodeCommentReply:
		return i18n.T(ctx, "notif.episode_comment_reply", anime, ep)
	case KindArticleCommentReply:
		return i18n.T(ctx, "notif.article_comment_reply", article)
	case KindSanction:
		return i18n.T(ctx, "notif.moderation_sanction")
	case KindSanctionRevoked:
		return i18n.T(ctx, "notif.moderation_sanction_revoked")
	case KindAppealApproved:
		return i18n.T(ctx, "notif.moderation_appeal_approved")
	case KindAppealRejected:
		return i18n.T(ctx, "notif.moderation_appeal_rejected")
	}
	return ""
}

// MarkRead отмечает одно уведомление прочитанным (только своё).
func (s *Service) MarkRead(ctx context.Context, userID, id int64) error {
	_, err := db.New(s.DB).MarkNotificationRead(ctx, db.MarkNotificationReadParams{
		ID:     id,
		UserID: userID,
	})
	return err
}

// MarkAllRead отмечает все непрочитанные уведомления зрителя прочитанными.
func (s *Service) MarkAllRead(ctx context.Context, userID int64) error {
	_, err := db.New(s.DB).MarkAllNotificationsRead(ctx, userID)
	return err
}

// Run — цикл воркера до отмены контекста. Ошибки пишутся в журнал без PII.
func (s *Service) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		if s.InAppOn {
			if _, err := s.FanoutInAppDue(ctx); err != nil && ctx.Err() == nil {
				slogNotify("уведомления на сайте: постановка", err)
			}
		}
		var did bool
		if !s.EmailOff {
			if _, err := s.FanoutDue(ctx); err != nil && ctx.Err() == nil {
				slogNotify("рассылка: постановка в очередь", err)
			}
			var err error
			did, err = s.ProcessOne(ctx)
			if err != nil && ctx.Err() == nil {
				slogNotify("рассылка: обработка задания", err)
			}
		}
		if !did {
			s.pause(pollIdle)
		}
	}
}

func slogNotify(msg string, err error) {
	slog.Error(msg, "err", logsafe.Scrub(err.Error()))
}

func backoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return time.Minute
	case attempts == 2:
		return 5 * time.Minute
	case attempts == 3:
		return 15 * time.Minute
	case attempts == 4:
		return time.Hour
	case attempts == 5:
		return 6 * time.Hour
	case attempts == 6:
		return 12 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func clipErr(s string) string {
	s = logsafe.Scrub(s)
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) > maxErrLen {
		r := []rune(s)
		s = string(r[:maxErrLen])
	}
	return s
}

func errText(s string) pgtype.Text {
	if s == "" {
		return pgtype.Text{}
	}
	return pgtype.Text{String: s, Valid: true}
}

func composeMail(ctx context.Context, base string, row db.GetNotifyJobMailRow, tok string) mail.Message {
	lang := i18n.Parse(row.Locale)
	ctx = i18n.With(ctx, lang, "/")
	anime := row.AnimeTitle
	if lang == i18n.EN && row.AnimeTitleEn != "" {
		anime = row.AnimeTitleEn
	}
	epTitle := row.EpisodeTitle
	if lang == i18n.EN && row.EpisodeTitleEn != "" {
		epTitle = row.EpisodeTitleEn
	}
	suffix := ""
	if epTitle != "" {
		suffix = i18n.T(ctx, "mail.episode_notify.title_suffix", epTitle)
	}
	base = strings.TrimRight(base, "/")
	num := int(row.Number)
	link := base + "/anime/" + row.Slug + "/episodes/" + strconv.Itoa(num)
	unsub := base + unsubPath + "?t=" + tok
	return mail.Message{
		To:      row.Email,
		Subject: i18n.T(ctx, "mail.episode_notify.subject", anime, num),
		Text:    i18n.T(ctx, "mail.episode_notify.body", anime, num, suffix, link, unsub),
		HTML: i18n.T(ctx, "mail.episode_notify.html",
			html.EscapeString(anime), num, html.EscapeString(suffix),
			html.EscapeString(link), html.EscapeString(unsub)),
		ListUnsubscribe: unsub,
	}
}
