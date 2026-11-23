package democatalog

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/poster"
)

// Item — строка отчёта seed/purge (без секретов).
type Item struct {
	ID     int64
	Slug   string
	Title  string
	Year   int
	Status string
}

func (it Item) Line() string {
	return fmt.Sprintf("%s\t%s\t%d\t%s", it.Slug, it.Title, it.Year, it.Status)
}

// List возвращает все тайтлы со слагом demo-*, по слагу.
func List(ctx context.Context, q *db.Queries) ([]Item, error) {
	rows, err := q.AdminListDemoAnime(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Item, 0, len(rows))
	for _, r := range rows {
		out = append(out, Item{ID: r.ID, Slug: r.Slug, Title: r.Title, Year: int(r.Year), Status: string(r.Status)})
	}
	return out, nil
}

// Seed создаёт или обновляет демо-карточки, ставит программные постеры и публикует их.
// Жанры сайта при необходимости заводятся. Серии и записи прав не создаются.
func Seed(ctx context.Context, s manage.Service, actor manage.Actor) (created, updated int, items []Item, err error) {
	if s.Posters == nil {
		return 0, 0, nil, fmt.Errorf("democatalog: задайте APP_POSTER_UPLOAD_DIR")
	}
	q := db.New(s.DB)
	gmap, err := ensureGenres(ctx, s, actor, q)
	if err != nil {
		return 0, 0, nil, err
	}
	for _, t := range Titles {
		if !strings.HasPrefix(t.Slug, Prefix) {
			return created, updated, items, fmt.Errorf("democatalog: слаг %q без префикса %s", t.Slug, Prefix)
		}
		gids, err := genreIDs(gmap, t.Genres)
		if err != nil {
			return created, updated, items, err
		}
		in := manage.AnimeInput{
			Slug: t.Slug, Title: t.Title, TitleEn: t.TitleEn, AltTitles: t.Alt,
			Synopsis: t.Synopsis, Kind: t.Kind, Year: fmt.Sprintf("%d", t.Year),
			AgeRating: "18+", ReleaseStatus: t.Release,
		}
		id, isNew, err := upsert(ctx, s, q, actor, in)
		if err != nil {
			return created, updated, items, fmt.Errorf("%s: %w", t.Slug, err)
		}
		if err := s.SetTerms(ctx, actor, id, gids, nil); err != nil {
			return created, updated, items, fmt.Errorf("%s: жанры: %w", t.Slug, err)
		}
		raw, err := PosterPNG(t)
		if err != nil {
			return created, updated, items, fmt.Errorf("%s: постер: %w", t.Slug, err)
		}
		enc, err := poster.Process(bytes.NewReader(raw))
		if err != nil {
			return created, updated, items, fmt.Errorf("%s: перекодирование постера: %w", t.Slug, err)
		}
		if _, err := s.SetPoster(ctx, actor, id, enc, len(raw)); err != nil {
			return created, updated, items, fmt.Errorf("%s: сохранение постера: %w", t.Slug, err)
		}
		if err := s.SetAnimePublished(ctx, actor, id, true); err != nil && err != manage.ErrNoChange {
			return created, updated, items, fmt.Errorf("%s: публикация: %w", t.Slug, err)
		}
		if isNew {
			created++
		} else {
			updated++
		}
		items = append(items, Item{ID: id, Slug: t.Slug, Title: t.Title, Year: t.Year, Status: "published"})
	}
	return created, updated, items, nil
}

// Purge удаляет все тайтлы со слагом demo-* (каскад, плюс файлы постеров через DeleteAnime).
func Purge(ctx context.Context, s manage.Service, actor manage.Actor) (int, []Item, error) {
	q := db.New(s.DB)
	list, err := List(ctx, q)
	if err != nil {
		return 0, nil, err
	}
	for _, it := range list {
		if err := s.DeleteAnime(ctx, actor, it.ID); err != nil {
			return 0, list, fmt.Errorf("%s: %w", it.Slug, err)
		}
	}
	return len(list), list, nil
}

func upsert(ctx context.Context, s manage.Service, q *db.Queries, actor manage.Actor, in manage.AnimeInput) (id int64, created bool, err error) {
	id, err = q.AdminGetAnimeIDBySlug(ctx, in.Slug)
	if err != nil {
		id, err = s.CreateAnime(ctx, actor, in)
		return id, true, err
	}
	return id, false, s.UpdateAnime(ctx, actor, id, in)
}

func ensureGenres(ctx context.Context, s manage.Service, actor manage.Actor, q *db.Queries) (map[string]int64, error) {
	rows, err := q.AdminListGenres(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]int64, len(StandardGenres)+len(rows))
	for _, r := range rows {
		m[r.Slug] = r.ID
	}
	for _, g := range StandardGenres {
		if _, ok := m[g.Slug]; ok {
			continue
		}
		id, err := s.CreateTerm(ctx, actor, manage.Genre, g.Slug, g.Name, g.NameEn)
		if err != nil {
			return nil, fmt.Errorf("жанр %s: %w", g.Slug, err)
		}
		m[g.Slug] = id
	}
	return m, nil
}

func genreIDs(m map[string]int64, slugs []string) ([]int64, error) {
	ids := make([]int64, 0, len(slugs))
	for _, sl := range slugs {
		id, ok := m[sl]
		if !ok {
			return nil, fmt.Errorf("нет жанра %s", sl)
		}
		ids = append(ids, id)
	}
	return ids, nil
}
