// Package watchlist — список «Буду смотреть» (ADR 0080, флаг watchlist).
package watchlist

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/web/view"
)

const (
	// PageSize — размер страницы списка с постерами (ключ — id).
	PageSize int32 = 24
)

// ErrNotFound — тайтл не опубликован или slug неверный.
var ErrNotFound = errors.New("watchlist: title not found")

// ErrAlreadyWatching — у зрителя уже есть прогресс по тайтлу; в список не добавляется.
var ErrAlreadyWatching = errors.New("watchlist: already watching")

// Service хранит список «Буду смотреть» и читает его с фильтром публикации и прав.
type Service struct {
	DB *pgxpool.Pool
}

// Item — строка списка с идентификатором для ключевой пагинации.
type Item struct {
	ID   int64
	Card view.Card
}

// Toggle переключает тайтл в списке. При добавлении, если по тайтлу уже есть
// прогресс просмотра, возвращает ErrAlreadyWatching и строку не создаёт.
func (s *Service) Toggle(ctx context.Context, userID int64, slug string) (on bool, err error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)
	a, err := q.GetPublishedAnimeBySlug(ctx, slug)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	have, err := q.AnimeOnWatchlist(ctx, db.AnimeOnWatchlistParams{ViewerID: userID, AnimeID: a.ID})
	if err != nil {
		return false, err
	}
	if have {
		if _, err := q.RemoveWatchlist(ctx, db.RemoveWatchlistParams{ViewerID: userID, AnimeID: a.ID}); err != nil {
			return false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return false, err
		}
		return false, nil
	}
	watching, err := q.AnimeHasWatchProgress(ctx, db.AnimeHasWatchProgressParams{ViewerID: userID, AnimeID: a.ID})
	if err != nil {
		return false, err
	}
	if watching {
		return false, ErrAlreadyWatching
	}
	if _, err := q.AddWatchlist(ctx, db.AddWatchlistParams{ViewerID: userID, AnimeID: a.ID}); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// OnList — состоит ли тайтл в списке зрителя.
func (s *Service) OnList(ctx context.Context, userID, animeID int64) (bool, error) {
	return db.New(s.DB).AnimeOnWatchlist(ctx, db.AnimeOnWatchlistParams{ViewerID: userID, AnimeID: animeID})
}

// List — свой список (ключ beforeID=0 — первая страница). lim 0 = PageSize.
// Язык подписей берётся из ctx (i18n.With).
func (s *Service) List(ctx context.Context, userID int64, country string, beforeID int64, lim int32) (items []Item, next int64, err error) {
	return pageOf(ctx, s.DB, func(q *db.Queries, n int32) ([]db.ListViewerWatchlistRow, error) {
		return q.ListViewerWatchlist(ctx, db.ListViewerWatchlistParams{
			ViewerID: userID, Country: country, BeforeID: beforeID, Lim: n,
		})
	}, lim)
}

// ListPublic — список публичного профиля; 0 строк, если список скрыт.
func (s *Service) ListPublic(ctx context.Context, publicID, country string, beforeID int64, lim int32) (items []Item, next int64, err error) {
	return pageOf(ctx, s.DB, func(q *db.Queries, n int32) ([]db.ListPublicWatchlistRow, error) {
		return q.ListPublicWatchlist(ctx, db.ListPublicWatchlistParams{
			PublicID: publicID, Country: country, BeforeID: beforeID, Lim: n,
		})
	}, lim)
}

// PublicPref — значение переключателя «показывать в профиле».
func (s *Service) PublicPref(ctx context.Context, userID int64) (bool, error) {
	on, err := db.New(s.DB).GetWatchlistPublic(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	return on, nil
}

// SetPublic включает или выключает показ списка на публичном профиле.
func (s *Service) SetPublic(ctx context.Context, userID int64, on bool) error {
	return db.New(s.DB).SetWatchlistPublic(ctx, db.SetWatchlistPublicParams{ID: userID, IsPublic: on})
}

func pageOf[T any](ctx context.Context, pool *pgxpool.Pool, load func(*db.Queries, int32) ([]T, error), lim int32) ([]Item, int64, error) {
	n := lim
	if n <= 0 || n > PageSize {
		n = PageSize
	}
	rows, err := load(db.New(pool), n+1)
	if err != nil {
		return nil, 0, err
	}
	var next int64
	if int32(len(rows)) > n {
		rows = rows[:n]
		next = -1
	}
	items := make([]Item, 0, len(rows))
	for _, r := range rows {
		it, ok := asItem(ctx, r)
		if !ok {
			return nil, 0, fmt.Errorf("watchlist: unexpected row type %T", r)
		}
		items = append(items, it)
	}
	if next < 0 && len(items) > 0 {
		next = items[len(items)-1].ID
	} else {
		next = 0
	}
	return items, next, nil
}

func asItem(ctx context.Context, r any) (Item, bool) {
	switch v := r.(type) {
	case db.ListViewerWatchlistRow:
		return rowItem(ctx, v.ID, v.AnimeID, v.Slug, v.Title, v.TitleEn, v.Kind, v.Year, v.AgeRating, v.ReleaseStatus), true
	case db.ListPublicWatchlistRow:
		return rowItem(ctx, v.ID, v.AnimeID, v.Slug, v.Title, v.TitleEn, v.Kind, v.Year, v.AgeRating, v.ReleaseStatus), true
	default:
		return Item{}, false
	}
}

func rowItem(ctx context.Context, id, animeID int64, slug, title, titleEn string, kind db.AnimeKind, year int16, age string, rel db.ReleaseStatus) Item {
	name := title
	if i18n.LangFrom(ctx) == i18n.EN && titleEn != "" {
		name = titleEn
	}
	return Item{
		ID: id,
		Card: view.Card{
			ID:          animeID,
			Slug:        slug,
			Title:       name,
			KindLabel:   view.KindLabel(ctx, string(kind)),
			Year:        int(year),
			AgeRating:   age,
			Status:      string(rel),
			StatusLabel: view.ReleaseLabel(ctx, string(rel)),
			CoverURL:    view.Cover(animeID, slug),
		},
	}
}
