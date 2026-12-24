// Package article — публичные статьи, комментарии, лайки и закладки (L4, ADR 0034).
package article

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

	"goanime/internal/comment"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/logsafe"
	"goanime/web/view"
)

var (
	ErrNotFound    = errors.New("article: не найдено")
	ErrThrottled   = errors.New("article: слишком много попыток")
	ErrUnconfirmed = errors.New("article: адрес не подтверждён")
	ErrForbidden   = errors.New("article: нельзя")
	ErrInvalid     = errors.New("article: неверные данные")
	ErrEditExpired = errors.New("article: срок правки истёк")
	ErrParent      = errors.New("article: ответ невозможен")
)

// Invalid — ошибки полей формы.
type Invalid map[string]string

func (v Invalid) Error() string { return "article: неверные поля" }

const (
	PageSize       = 20
	MaxPage        = 500
	CommentMin     = 3
	CommentMax     = 2000
	CommentWindow  = 15 * 60 // секунд
	CommentLimit   = 5
	ReactWindow    = 3
	ReactLimit     = 10
	EditWindow     = 15 * time.Minute
	BookmarksLimit = 100
)

// Service — публичные операции. Пишет только подтверждённый зритель; гость не читает (это решает HTTP).
type Service struct {
	DB interface{ db.DBTX }
	// Muted — активна ли санкция «комментарии» (nil — не проверять).
	Muted func(ctx context.Context, viewerID int64) (bool, error)
	// NotifyReplies — уведомления на сайте об ответах (ADR 0096, флаг in_app_notifications).
	NotifyReplies bool
	// RespectMutes — не уведомлять автора, скрывшего отвечающего (флаг user_mute).
	RespectMutes bool
}

// ListFilter — год публикации (UTC) и слаг связанного тайтла.
type ListFilter struct {
	Year      int
	AnimeSlug string
	Page      int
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
		return comment.ErrMuted
	}
	return nil
}

func (s Service) List(ctx context.Context, f ListFilter) (view.ArticleList, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.Page > MaxPage {
		return view.ArticleList{}, ErrInvalid
	}
	if f.Year < 0 || f.Year > 2100 {
		return view.ArticleList{}, ErrInvalid
	}
	slug := strings.TrimSpace(f.AnimeSlug)
	if slug != "" && (len(slug) > 128 || strings.ContainsAny(slug, " \t\n")) {
		return view.ArticleList{}, ErrInvalid
	}
	q := s.q()
	n, err := q.CountPublicArticles(ctx, db.CountPublicArticlesParams{Year: int32(f.Year), AnimeSlug: slug})
	if err != nil {
		return view.ArticleList{}, err
	}
	rows, err := q.ListPublicArticles(ctx, db.ListPublicArticlesParams{
		Year: int32(f.Year), AnimeSlug: slug, Lim: PageSize, Off: int32((f.Page - 1) * PageSize),
	})
	if err != nil {
		return view.ArticleList{}, err
	}
	out := view.ArticleList{Total: int(n), Page: f.Page, Year: f.Year, AnimeSlug: slug}
	for _, r := range rows {
		it := view.ArticleItem{Slug: r.Slug, Title: i18n.PickContent(ctx, r.Title, r.TitleEn), Lead: i18n.PickContent(ctx, r.Lead, r.LeadEn), Date: FormatDate(r.PublishedAt.Time), DateISO: r.PublishedAt.Time.UTC().Format("2006-01-02")}
		if r.AnimeSlug.Valid && r.AnimeSlug.String != "" {
			it.AnimeSlug, it.AnimeTitle = r.AnimeSlug.String, i18n.Pick(ctx, r.AnimeTitle.String, r.AnimeTitleEn.String)
		}
		out.Items = append(out.Items, it)
	}
	years, err := q.ListPublicArticleYears(ctx)
	if err != nil {
		return out, err
	}
	for _, y := range years {
		v := fmt.Sprintf("%d", y)
		out.YearOptions = append(out.YearOptions, view.Option{Value: v, Label: v, Selected: int(y) == f.Year})
	}
	titles, err := q.ListPublicArticleTitles(ctx)
	if err != nil {
		return out, err
	}
	for _, t := range titles {
		out.TitleOptions = append(out.TitleOptions, view.Option{Value: t.Slug, Label: i18n.Pick(ctx, t.Title, t.TitleEn), Selected: t.Slug == slug})
	}
	if int(n) > f.Page*PageSize {
		out.NextPage = f.Page + 1
	}
	if f.Page > 1 {
		out.PrevPage = f.Page - 1
	}
	return out, nil
}

// Get — опубликованная статья по слагу; нет или ещё не время — ErrNotFound.
func (s Service) Get(ctx context.Context, slug string, userID int64) (view.ArticlePage, error) {
	r, err := s.q().GetPublicArticle(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return view.ArticlePage{}, ErrNotFound
		}
		return view.ArticlePage{}, err
	}
	p := view.ArticlePage{
		Slug: r.Slug, Title: i18n.PickContent(ctx, r.Title, r.TitleEn), Lead: i18n.PickContent(ctx, r.Lead, r.LeadEn), BodyHTML: RenderMarkdown(i18n.PickContent(ctx, r.Body, r.BodyEn)),
		Date: FormatDate(r.PublishedAt.Time), DateISO: r.PublishedAt.Time.UTC().Format("2006-01-02"),
	}
	if r.UpdatedAt.Time.After(r.PublishedAt.Time.Add(time.Minute)) {
		p.Edited = FormatDate(r.UpdatedAt.Time)
	}
	if r.AnimeSlug.Valid && r.AnimeSlug.String != "" {
		card := view.Card{
			ID: r.AnimeID.Int64, Slug: r.AnimeSlug.String, Title: i18n.Pick(ctx, r.AnimeTitle.String, r.AnimeTitleEn.String),
			CoverURL: view.Cover(r.AnimeID.Int64, r.AnimeSlug.String),
		}
		if r.AnimeKind.Valid {
			card.KindLabel = view.KindLabel(ctx, string(r.AnimeKind.AnimeKind))
		}
		if r.AnimeYear.Valid {
			card.Year = int(r.AnimeYear.Int16)
		}
		if r.AnimeAge.Valid {
			card.AgeRating = r.AnimeAge.String
		}
		if r.AnimeRelease.Valid {
			card.Status = string(r.AnimeRelease.ReleaseStatus)
			card.StatusLabel = view.ReleaseLabel(ctx, string(r.AnimeRelease.ReleaseStatus))
		}
		p.Anime = card
	}
	likes, err := s.q().CountArticleLikes(ctx, r.ID)
	if err != nil {
		return p, err
	}
	p.Likes = int(likes)
	p.ID = r.ID
	if userID > 0 {
		liked, err := s.q().ArticleLikedBy(ctx, db.ArticleLikedByParams{ArticleID: r.ID, UserID: userID})
		if err != nil {
			return p, err
		}
		book, err := s.q().ArticleBookmarkedBy(ctx, db.ArticleBookmarkedByParams{ArticleID: r.ID, UserID: userID})
		if err != nil {
			return p, err
		}
		p.Liked, p.Bookmarked = liked, book
	}
	cs, err := s.q().ListPublicComments(ctx, r.ID)
	if err != nil {
		return p, err
	}
	byID := map[int64]*view.ArticleComment{}
	for _, c := range cs {
		item := view.ArticleComment{
			ID: c.ID, Body: c.Body, Date: FormatDate(c.CreatedAt.Time),
			Author: commentAuthor(c.Nickname, c.ViewerID), Own: userID > 0 && c.ViewerID.Valid && c.ViewerID.Int64 == userID,
			AuthorID: c.ViewerID.Int64,
			Editable: userID > 0 && c.ViewerID.Valid && c.ViewerID.Int64 == userID && time.Since(c.CreatedAt.Time) <= EditWindow,
		}
		if c.EditedAt.Valid {
			item.Edited = true
		}
		if c.ParentID.Valid {
			item.ParentID = c.ParentID.Int64
		}
		p.Comments = append(p.Comments, item)
		byID[c.ID] = &p.Comments[len(p.Comments)-1]
	}
	_ = byID
	return p, nil
}

func commentAuthor(nick string, id pgtype.Int8) string {
	nick = strings.TrimSpace(nick)
	if nick != "" {
		return nick
	}
	if id.Valid {
		return "Зритель"
	}
	return "Удалённый аккаунт"
}

func (s Service) visibleID(ctx context.Context, slug string) (int64, error) {
	r, err := s.q().GetPublicArticle(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return r.ID, nil
}

func (s Service) throttle(ctx context.Context, key string, window, limit int) error {
	if len(key) > 100 {
		key = key[:100]
	}
	n, err := s.q().ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: key, WindowSecs: float64(window)})
	if err != nil {
		return fmt.Errorf("article: throttle: %w", err)
	}
	if n > int32(limit) {
		return ErrThrottled
	}
	return nil
}

// AddComment — комментарий или ответ (один уровень) от подтверждённого зрителя.
func (s Service) AddComment(ctx context.Context, slug string, userID int64, ip, body string, parentID int64) (int64, error) {
	if userID <= 0 {
		return 0, ErrForbidden
	}
	if err := s.muted(ctx, userID); err != nil {
		return 0, err
	}
	body, err := cleanComment(ctx, body)
	if err != nil {
		return 0, err
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return 0, err
	}
	if err := s.throttle(ctx, "ac:"+fmt.Sprintf("%d", userID), CommentWindow, CommentLimit); err != nil {
		return 0, err
	}
	_ = ip
	var parent pgtype.Int8
	if parentID > 0 {
		p, err := s.q().GetArticleComment(ctx, parentID)
		if err != nil || p.ArticleID != id || p.HiddenAt.Valid || p.DeletedAt.Valid || p.ParentID.Valid {
			return 0, ErrParent
		}
		parent = pgtype.Int8{Int64: parentID, Valid: true}
	}
	row, err := s.q().InsertArticleComment(ctx, db.InsertArticleCommentParams{
		ArticleID: id, ViewerID: pgtype.Int8{Int64: userID, Valid: true}, ParentID: parent, Body: body,
	})
	if err != nil {
		return 0, err
	}
	if parent.Valid && s.NotifyReplies {
		// Best-effort: сбой уведомления не отменяет сохранённый ответ (ADR 0096).
		if _, err := s.q().InsertArticleCommentReplyNotification(ctx, db.InsertArticleCommentReplyNotificationParams{
			ReplyID: row.ID, RespectMute: s.RespectMutes,
		}); err != nil {
			slog.Error("уведомление об ответе на комментарий к статье", "err", logsafe.Scrub(err.Error()))
		}
	}
	return row.ID, nil
}

func (s Service) EditComment(ctx context.Context, slug string, userID, commentID int64, body string) error {
	if userID <= 0 {
		return ErrForbidden
	}
	if err := s.muted(ctx, userID); err != nil {
		return err
	}
	body, err := cleanComment(ctx, body)
	if err != nil {
		return err
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return err
	}
	c, err := s.q().GetArticleComment(ctx, commentID)
	if err != nil || c.ArticleID != id {
		return ErrNotFound
	}
	n, err := s.q().UpdateArticleCommentBody(ctx, db.UpdateArticleCommentBodyParams{ID: commentID, Body: body, ViewerID: pgtype.Int8{Int64: userID, Valid: true}})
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

func (s Service) DeleteOwnComment(ctx context.Context, slug string, userID, commentID int64) error {
	if userID <= 0 {
		return ErrForbidden
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return err
	}
	c, err := s.q().GetArticleComment(ctx, commentID)
	if err != nil || c.ArticleID != id {
		return ErrNotFound
	}
	n, err := s.q().SoftDeleteOwnComment(ctx, db.SoftDeleteOwnCommentParams{ID: commentID, ViewerID: pgtype.Int8{Int64: userID, Valid: true}})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrForbidden
	}
	return nil
}

func (s Service) ReportComment(ctx context.Context, slug string, userID, commentID int64, reason, details string) error {
	if userID <= 0 {
		return ErrForbidden
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return err
	}
	c, err := s.q().GetArticleComment(ctx, commentID)
	if err != nil || c.ArticleID != id || c.HiddenAt.Valid || c.DeletedAt.Valid {
		return ErrNotFound
	}
	if c.ViewerID.Valid && c.ViewerID.Int64 == userID {
		return ErrForbidden
	}
	return comment.FileReport(ctx, s.q(), userID, "article_comment", commentID, reason, details)
}

func (s Service) ToggleLike(ctx context.Context, slug string, userID int64) error {
	if userID <= 0 {
		return ErrForbidden
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return err
	}
	if err := s.throttle(ctx, "al:"+fmt.Sprintf("%d", userID), ReactWindow, ReactLimit); err != nil {
		return err
	}
	n, err := s.q().DeleteArticleLike(ctx, db.DeleteArticleLikeParams{ArticleID: id, UserID: userID})
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return s.q().InsertArticleLike(ctx, db.InsertArticleLikeParams{ArticleID: id, UserID: userID})
}

func (s Service) ToggleBookmark(ctx context.Context, slug string, userID int64) error {
	if userID <= 0 {
		return ErrForbidden
	}
	id, err := s.visibleID(ctx, slug)
	if err != nil {
		return err
	}
	if err := s.throttle(ctx, "ab:"+fmt.Sprintf("%d", userID), ReactWindow, ReactLimit); err != nil {
		return err
	}
	n, err := s.q().DeleteArticleBookmark(ctx, db.DeleteArticleBookmarkParams{ArticleID: id, UserID: userID})
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return s.q().InsertArticleBookmark(ctx, db.InsertArticleBookmarkParams{ArticleID: id, UserID: userID})
}

func (s Service) Bookmarks(ctx context.Context, userID int64) ([]view.ArticleItem, error) {
	if userID <= 0 {
		return nil, ErrForbidden
	}
	rows, err := s.q().ListArticleBookmarks(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []view.ArticleItem
	for _, r := range rows {
		out = append(out, view.ArticleItem{Slug: r.Slug, Title: i18n.PickContent(ctx, r.Title, r.TitleEn), Lead: i18n.PickContent(ctx, r.Lead, r.LeadEn), Date: FormatDate(r.PublishedAt.Time), DateISO: r.PublishedAt.Time.UTC().Format("2006-01-02")})
	}
	return out, nil
}

func cleanComment(ctx context.Context, s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSpace(s)
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return "", Invalid{"body": i18n.T(ctx, "error.comment_article_body")}
	}
	for _, r := range s {
		if r < 32 && r != '\n' && r != '\t' {
			return "", Invalid{"body": i18n.T(ctx, "error.comment_article_body")}
		}
	}
	n := utf8.RuneCountInString(s)
	if n < CommentMin || n > CommentMax {
		return "", Invalid{"body": i18n.T(ctx, "error.comment_body_len", CommentMin, CommentMax)}
	}
	return s, nil
}

var ruMonths = []string{"", "января", "февраля", "марта", "апреля", "мая", "июня", "июля", "августа", "сентября", "октября", "ноября", "декабря"}

// FormatDate — дата публикации по UTC, как «2 марта 2026».
func FormatDate(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%d %s %d", t.Day(), ruMonths[t.Month()], t.Year())
}
