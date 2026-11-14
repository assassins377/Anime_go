package manage

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
)

// ArticleInput — поля формы статьи.
type ArticleInput struct {
	Slug, Title, TitleEn, Lead, LeadEn, Body, BodyEn, AnimeID, Status, PublishedAt string
}

const (
	articleTitleMin = 3
	articleTitleMax = 200
	articleLeadMax  = 500
	articleBodyMin  = 10
	articleBodyMax  = 100000
)

var articleStatuses = []string{"draft", "published", "archived"}

type articleFields struct {
	Slug, Title, TitleEn, Lead, LeadEn, Body, BodyEn, Status string
	AnimeID                                                  pgtype.Int8
	PublishedAt                                              pgtype.Timestamptz
}

func parseArticle(raw ArticleInput, requireBody bool) (articleFields, error) {
	bad := Invalid{}
	slug, ok := clean(strings.ToLower(raw.Slug), false)
	if !ok || !slugRe.MatchString(slug) || len(slug) == 0 || len(slug) > 128 {
		bad["slug"] = "Слаг: латиница в нижнем регистре, цифры и дефисы, до 128 символов."
	}
	title, ok := clean(raw.Title, false)
	if !ok || runes(title) < articleTitleMin || runes(title) > articleTitleMax {
		bad["title"] = fmt.Sprintf("Заголовок: от %d до %d символов.", articleTitleMin, articleTitleMax)
	}
	lead, ok := clean(raw.Lead, true)
	if !ok || runes(lead) > articleLeadMax {
		bad["lead"] = fmt.Sprintf("Анонс: до %d символов.", articleLeadMax)
	}
	body, ok := clean(raw.Body, true)
	if !ok || (requireBody && (runes(body) < articleBodyMin || runes(body) > articleBodyMax)) {
		bad["body"] = fmt.Sprintf("Текст: от %d до %d символов, Markdown без сырого HTML.", articleBodyMin, articleBodyMax)
	}
	titleEn, ok := clean(raw.TitleEn, false)
	if !ok || (runes(titleEn) > 0 && (runes(titleEn) < articleTitleMin || runes(titleEn) > articleTitleMax)) {
		bad["title_en"] = fmt.Sprintf("Заголовок (EN): от %d до %d символов или пусто.", articleTitleMin, articleTitleMax)
	}
	leadEn, ok := clean(raw.LeadEn, true)
	if !ok || runes(leadEn) > articleLeadMax {
		bad["lead_en"] = fmt.Sprintf("Анонс (EN): до %d символов.", articleLeadMax)
	}
	bodyEn, ok := clean(raw.BodyEn, true)
	if !ok || (runes(bodyEn) > 0 && (runes(bodyEn) < articleBodyMin || runes(bodyEn) > articleBodyMax)) {
		bad["body_en"] = fmt.Sprintf("Текст (EN): от %d до %d символов, Markdown без сырого HTML, или пусто.", articleBodyMin, articleBodyMax)
	}
	st := strings.TrimSpace(raw.Status)
	if st == "" {
		st = "draft"
	}
	if !in(st, articleStatuses) {
		bad["status"] = "Неверное состояние."
	}
	var anime pgtype.Int8
	if s := strings.TrimSpace(raw.AnimeID); s != "" && s != "0" {
		var id int64
		if _, err := fmt.Sscan(s, &id); err != nil || id <= 0 {
			bad["anime_id"] = "Выберите опубликованный тайтл или оставьте пустым."
		} else {
			anime = pgtype.Int8{Int64: id, Valid: true}
		}
	}
	var pub pgtype.Timestamptz
	if s := strings.TrimSpace(raw.PublishedAt); s != "" {
		t, err := parseAdminTime(s)
		if err != nil {
			bad["published_at"] = "Дата публикации: ГГГГ-ММ-ДД ЧЧ:ММ (UTC)."
		} else {
			pub = pgtype.Timestamptz{Time: t, Valid: true}
		}
	}
	if st == "published" && !pub.Valid {
		pub = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
	}
	if len(bad) > 0 {
		return articleFields{}, bad
	}
	return articleFields{Slug: slug, Title: title, TitleEn: titleEn, Lead: lead, LeadEn: leadEn, Body: body, BodyEn: bodyEn, Status: st, AnimeID: anime, PublishedAt: pub}, nil
}

// ParseAdminArticleTime — дата публикации из формы админки (UTC).
func ParseAdminArticleTime(s string) (time.Time, error) {
	return parseAdminTime(s)
}

func parseAdminTime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("time")
}

func likePattern(q string) string {
	q = strings.TrimSpace(q)
	if q == "" {
		return ""
	}
	if utf8.RuneCountInString(q) > 100 {
		q = string([]rune(q)[:100])
	}
	q = strings.ReplaceAll(q, `\`, `\\`)
	q = strings.ReplaceAll(q, `%`, `\%`)
	q = strings.ReplaceAll(q, `_`, `\_`)
	return "%" + q + "%"
}

func (s Service) ListArticles(ctx context.Context, status, query string, page int) ([]db.AdminListArticlesRow, int, error) {
	if page < 1 || page > 10000 {
		page = 1
	}
	if status != "" && !in(status, articleStatuses) {
		status = ""
	}
	q := db.New(s.DB)
	pat := likePattern(query)
	rows, err := q.AdminListArticles(ctx, db.AdminListArticlesParams{Status: status, QLike: pat, Lim: PageSize, Off: int32((page - 1) * PageSize)})
	if err != nil {
		return nil, 0, err
	}
	n, err := q.AdminCountArticles(ctx, db.AdminCountArticlesParams{Status: status, QLike: pat})
	return rows, int(n), err
}

func (s Service) Article(ctx context.Context, id int64) (db.AdminGetArticleRow, error) {
	r, err := db.New(s.DB).AdminGetArticle(ctx, id)
	if err != nil {
		if err == pgx.ErrNoRows {
			return r, ErrNotFound
		}
		return r, err
	}
	return r, nil
}

func (s Service) PublishedAnimeOptions(ctx context.Context) ([]db.ListPublishedAnimeOptionsRow, error) {
	return db.New(s.DB).ListPublishedAnimeOptions(ctx)
}

func (s Service) CreateArticle(ctx context.Context, a Actor, in ArticleInput) (int64, error) {
	f, err := parseArticle(in, true)
	if err != nil {
		return 0, err
	}
	f.Status = "draft"
	f.PublishedAt = pgtype.Timestamptz{}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if f.AnimeID.Valid && !looksPresent(q, ctx, f.AnimeID) {
			return Invalid{"anime_id": "Связанный тайтл не опубликован или не найден."}
		}
		var cerr error
		id, cerr = q.InsertArticle(ctx, db.InsertArticleParams{
			Slug: f.Slug, Title: f.Title, TitleEn: f.TitleEn, Lead: f.Lead, LeadEn: f.LeadEn, Body: f.Body, BodyEn: f.BodyEn, AnimeID: f.AnimeID,
			Status: "draft", CreatedBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0},
		})
		if cerr != nil {
			return cerr
		}
		if err := writeRevision(ctx, q, a, id, "create", f); err != nil {
			return err
		}
		return audit(ctx, q, a, "article.create", "article", id, map[string]any{"slug": f.Slug, "title": f.Title})
	})
	return id, err
}

func looksPresent(q *db.Queries, ctx context.Context, id pgtype.Int8) bool {
	opts, err := q.ListPublishedAnimeOptions(ctx)
	if err != nil {
		return false
	}
	for _, o := range opts {
		if o.ID == id.Int64 {
			return true
		}
	}
	return false
}

func writeRevision(ctx context.Context, q *db.Queries, a Actor, id int64, action string, f articleFields) error {
	return q.InsertArticleRevision(ctx, db.InsertArticleRevisionParams{
		ArticleID: id, Action: action, Slug: f.Slug, Title: f.Title, TitleEn: f.TitleEn, Lead: f.Lead, LeadEn: f.LeadEn, Body: f.Body, BodyEn: f.BodyEn,
		AnimeID: f.AnimeID, Status: f.Status, PublishedAt: f.PublishedAt,
		ActorID: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Actor: clampActor(a.Name),
	})
}

func clampActor(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		s = "admin"
	}
	if utf8.RuneCountInString(s) > 64 {
		s = string([]rune(s)[:64])
	}
	return s
}

func fieldsFrom(r db.AdminGetArticleRow) articleFields {
	return articleFields{
		Slug: r.Slug, Title: r.Title, TitleEn: r.TitleEn, Lead: r.Lead, LeadEn: r.LeadEn, Body: r.Body, BodyEn: r.BodyEn, Status: r.Status,
		AnimeID: r.AnimeID, PublishedAt: r.PublishedAt,
	}
}

func (s Service) SaveArticle(ctx context.Context, a Actor, id int64, in ArticleInput) error {
	f, err := parseArticle(in, true)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetArticle(ctx, id)
		if err != nil {
			return err
		}
		// Сохранение не меняет состояние само; status берём из текущего, если форма не просит иное.
		f.Status = old.Status
		f.PublishedAt = old.PublishedAt
		if old.Status == "published" {
			// поля расписания можно уточнить через Schedule/Publish
			f.PublishedAt = old.PublishedAt
		}
		if f.AnimeID.Valid && !looksPresent(q, ctx, f.AnimeID) {
			return Invalid{"anime_id": "Связанный тайтл не опубликован или не найден."}
		}
		n, err := q.UpdateArticle(ctx, db.UpdateArticleParams{
			ID: id, Slug: f.Slug, Title: f.Title, TitleEn: f.TitleEn, Lead: f.Lead, LeadEn: f.LeadEn, Body: f.Body, BodyEn: f.BodyEn, AnimeID: f.AnimeID,
			Status: f.Status, PublishedAt: f.PublishedAt,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := writeRevision(ctx, q, a, id, "save", f); err != nil {
			return err
		}
		return audit(ctx, q, a, "article.save", "article", id, map[string]any{"slug": f.Slug})
	})
}

func (s Service) PublishArticle(ctx context.Context, a Actor, id int64, when time.Time) error {
	if when.IsZero() {
		when = time.Now().UTC()
	}
	action := "publish"
	if when.After(time.Now().UTC().Add(time.Minute)) {
		action = "schedule"
	}
	return s.setArticleStatus(ctx, a, id, "published", pgtype.Timestamptz{Time: when.UTC(), Valid: true}, action)
}

func (s Service) ArchiveArticle(ctx context.Context, a Actor, id int64) error {
	return s.setArticleStatus(ctx, a, id, "archived", pgtype.Timestamptz{}, "archive")
}

func (s Service) DraftArticle(ctx context.Context, a Actor, id int64) error {
	return s.setArticleStatus(ctx, a, id, "draft", pgtype.Timestamptz{}, "draft")
}

func (s Service) setArticleStatus(ctx context.Context, a Actor, id int64, status string, published pgtype.Timestamptz, action string) error {
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetArticle(ctx, id)
		if err != nil {
			return err
		}
		if old.Status == status && sameTime(old.PublishedAt, published) {
			return ErrNoChange
		}
		f := fieldsFrom(old)
		f.Status = status
		if status == "published" {
			if !published.Valid {
				published = pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
			}
			f.PublishedAt = published
		} else if status == "draft" {
			f.PublishedAt = pgtype.Timestamptz{}
		} else if status == "archived" {
			if !f.PublishedAt.Valid && old.PublishedAt.Valid {
				f.PublishedAt = old.PublishedAt
			}
			// archived may keep last published_at; constraint allows null unless published
		}
		n, err := q.UpdateArticle(ctx, db.UpdateArticleParams{
			ID: id, Slug: f.Slug, Title: f.Title, TitleEn: f.TitleEn, Lead: f.Lead, LeadEn: f.LeadEn, Body: f.Body, BodyEn: f.BodyEn, AnimeID: f.AnimeID,
			Status: f.Status, PublishedAt: f.PublishedAt,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := writeRevision(ctx, q, a, id, action, f); err != nil {
			return err
		}
		return audit(ctx, q, a, "article."+action, "article", id, map[string]any{"slug": f.Slug, "status": status})
	})
}

func sameTime(a, b pgtype.Timestamptz) bool {
	if a.Valid != b.Valid {
		return false
	}
	if !a.Valid {
		return true
	}
	return a.Time.Unix() == b.Time.Unix()
}

func (s Service) ArticleRevisions(ctx context.Context, id int64) ([]db.ListArticleRevisionsRow, error) {
	if _, err := s.Article(ctx, id); err != nil {
		return nil, err
	}
	return db.New(s.DB).ListArticleRevisions(ctx, id)
}

func (s Service) ArticleRevision(ctx context.Context, articleID, revID int64) (db.GetArticleRevisionRow, error) {
	r, err := db.New(s.DB).GetArticleRevision(ctx, db.GetArticleRevisionParams{ID: revID, ArticleID: articleID})
	if err != nil {
		if err == pgx.ErrNoRows {
			return r, ErrNotFound
		}
		return r, err
	}
	return r, nil
}

func (s Service) RestoreArticleRevision(ctx context.Context, a Actor, articleID, revID int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetArticle(ctx, articleID)
		if err != nil {
			return err
		}
		rev, err := q.GetArticleRevision(ctx, db.GetArticleRevisionParams{ID: revID, ArticleID: articleID})
		if err != nil {
			return err
		}
		f := articleFields{
			Slug: rev.Slug, Title: rev.Title, TitleEn: rev.TitleEn, Lead: rev.Lead, LeadEn: rev.LeadEn, Body: rev.Body, BodyEn: rev.BodyEn,
			Status: old.Status, AnimeID: rev.AnimeID, PublishedAt: old.PublishedAt,
		}
		n, err := q.UpdateArticle(ctx, db.UpdateArticleParams{
			ID: articleID, Slug: f.Slug, Title: f.Title, TitleEn: f.TitleEn, Lead: f.Lead, LeadEn: f.LeadEn, Body: f.Body, BodyEn: f.BodyEn, AnimeID: f.AnimeID,
			Status: f.Status, PublishedAt: f.PublishedAt,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		if err := writeRevision(ctx, q, a, articleID, "restore", f); err != nil {
			return err
		}
		return audit(ctx, q, a, "article.restore", "article", articleID, map[string]any{"revision": revID, "slug": f.Slug})
	})
}

func (s Service) ListArticleComments(ctx context.Context, filter string, before, after int64) ([]db.AdminListArticleCommentsRow, error) {
	switch filter {
	case "", "reported", "hidden", "deleted", "visible":
	default:
		filter = ""
	}
	if before < 0 {
		before = 0
	}
	if after < 0 {
		after = 0
	}
	if after > 0 {
		before = 0
	}
	rows, err := db.New(s.DB).AdminListArticleComments(ctx, db.AdminListArticleCommentsParams{Filter: filter, Before: before, After: after, Lim: PageSize})
	if after > 0 {
		slices.Reverse(rows)
	}
	return rows, err
}

func (s Service) HideArticleComment(ctx context.Context, a Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminHideComment(ctx, db.AdminHideCommentParams{ID: id, HiddenBy: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, "article_comment.hide", "article_comment", id, map[string]any{})
	})
}

func (s Service) UnhideArticleComment(ctx context.Context, a Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminUnhideComment(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, "article_comment.unhide", "article_comment", id, map[string]any{})
	})
}

func (s Service) DeleteArticleComment(ctx context.Context, a Actor, id int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		n, err := q.AdminDeleteComment(ctx, id)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, "article_comment.delete", "article_comment", id, map[string]any{})
	})
}
