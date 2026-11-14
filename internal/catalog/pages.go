package catalog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/rating"
	"goanime/web/view"
)

// ErrNotFound — сущности нет или она не опубликована (наружу неотличимо → 404).
var ErrNotFound = errors.New("not found")

var animeSlugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidAnimeSlug — формат slug тайтла (до 128 символов).
func ValidAnimeSlug(s string) bool { return len(s) <= 128 && animeSlugRe.MatchString(s) }

// ValidGenreSlug — формат slug жанра (до 64 символов).
func ValidGenreSlug(s string) bool { return len(s) <= 64 && genreRe.MatchString(s) }

// ValidStudioSlug — формат slug студии (до 64 символов, как у жанра).
func ValidStudioSlug(s string) bool { return ValidGenreSlug(s) }

// ParseIntStrict — только десятичные цифры (без знака, пробелов, ведущих нулей) в диапазоне [lo, hi].
func ParseIntStrict(s string, lo, hi int) (int, bool) {
	if s == "" || len(s) > 6 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= lo && n <= hi
}

func date(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return t.Time.Format("02.01.2006")
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Anime загружает опубликованный тайтл с жанрами, студиями и опубликованными эпизодами.
func (s Service) Anime(ctx context.Context, slug string) (view.AnimePage, error) {
	var p view.AnimePage
	a, err := s.Q.GetPublishedAnimeBySlug(ctx, slug)
	if err != nil {
		return p, notFound(err)
	}
	p = view.AnimePage{ID: a.ID, Slug: a.Slug, Title: i18n.Pick(ctx, a.Title, a.TitleEn), AltTitles: view.SplitAltTitles(a.AltTitles), Synopsis: i18n.Pick(ctx, a.Synopsis, a.SynopsisEn), KindLabel: view.KindLabel(ctx, string(a.Kind)),
		Year: int(a.Year), AgeRating: a.AgeRating, Status: string(a.ReleaseStatus), StatusLabel: view.ReleaseLabel(ctx, string(a.ReleaseStatus)), CoverURL: view.Cover(a.ID, a.Slug)}
	rs, err := s.Q.ListRelatedAnime(ctx, a.ID)
	if err != nil {
		return p, fmt.Errorf("related: %w", err)
	}
	for _, r := range rs {
		p.Related = append(p.Related, view.Card{ID: r.ID, Slug: r.Slug, Title: i18n.Pick(ctx, r.Title, r.TitleEn), KindLabel: view.KindLabel(ctx, string(r.Kind)), Year: int(r.Year),
			AgeRating: r.AgeRating, Status: string(r.ReleaseStatus), StatusLabel: view.ReleaseLabel(ctx, string(r.ReleaseStatus)), CoverURL: view.Cover(r.ID, r.Slug),
			Badge: view.RelationLabel(ctx, string(r.Relation))})
	}
	if s.Ratings {
		m, err := rating.Summaries(ctx, s.Q, []int64{a.ID})
		if err != nil {
			return p, err
		}
		p.Rating = view.RatingBlock{On: true, Summary: m[a.ID].View()}
		if err := rating.Fill(ctx, s.Q, p.Related); err != nil {
			return p, err
		}
	}
	gs, err := s.Q.ListGenresForAnime(ctx, a.ID)
	if err != nil {
		return p, fmt.Errorf("genres: %w", err)
	}
	for _, g := range gs {
		p.Genres = append(p.Genres, view.Named{Slug: g.Slug, Name: i18n.PickContent(ctx, g.Name, g.NameEn)})
	}
	ss, err := s.Q.ListStudiosForAnime(ctx, a.ID)
	if err != nil {
		return p, fmt.Errorf("studios: %w", err)
	}
	for _, st := range ss {
		p.Studios = append(p.Studios, view.Named{Slug: st.Slug, Name: i18n.PickContent(ctx, st.Name, st.NameEn)})
	}
	es, err := s.Q.ListPublishedEpisodes(ctx, a.ID)
	if err != nil {
		return p, fmt.Errorf("episodes: %w", err)
	}
	for _, e := range es {
		p.Episodes = append(p.Episodes, view.EpisodeRef{Number: int(e.Number), Title: view.EpisodeTitle(i18n.PickContent(ctx, e.Title, e.TitleEn)), Date: date(e.PublishedAt),
			URL: fmt.Sprintf("/anime/%s/episodes/%d", a.Slug, e.Number)})
	}
	return p, nil
}

// Episode загружает метаданные опубликованного эпизода опубликованного тайтла: шапку тайтла,
// сам эпизод и номера соседей — без жанров, студий, связанных тайтлов и полного списка серий.
func (s Service) Episode(ctx context.Context, slug string, n int) (view.EpisodePage, error) {
	var p view.EpisodePage
	a, err := s.Q.GetPublishedAnimeHeader(ctx, slug)
	if err != nil {
		return p, notFound(err)
	}
	e, err := s.Q.GetPublishedEpisodeByAnime(ctx, db.GetPublishedEpisodeByAnimeParams{AnimeID: a.ID, Number: int32(n)})
	if err != nil {
		return p, notFound(err)
	}
	nb, err := s.Q.GetEpisodeNeighbours(ctx, db.GetEpisodeNeighboursParams{AnimeID: a.ID, Number: e.Number})
	if err != nil {
		return p, fmt.Errorf("neighbours: %w", err)
	}
	p = view.EpisodePage{ID: e.ID, AnimeSlug: a.Slug, AnimeTitle: i18n.Pick(ctx, a.Title, a.TitleEn), CoverURL: view.Cover(a.ID, a.Slug), Number: int(e.Number),
		Title: view.EpisodeTitle(i18n.PickContent(ctx, e.Title, e.TitleEn)), Date: date(e.PublishedAt),
		Prev: episodeURL(a.Slug, nb.PrevNumber), Next: episodeURL(a.Slug, nb.NextNumber)}
	return p, nil
}

func episodeURL(slug string, n int32) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("/anime/%s/episodes/%d", slug, n)
}

// Genres — все жанры со счётчиками опубликованных тайтлов.
func (s Service) Genres(ctx context.Context) ([]view.Facet, error) {
	gs, err := s.Q.ListGenresWithCounts(ctx)
	if err != nil {
		return nil, err
	}
	out := []view.Facet{}
	for _, g := range gs {
		out = append(out, view.Facet{Label: i18n.PickContent(ctx, g.Name, g.NameEn), URL: "/genres/" + g.Slug, Count: int(g.AnimeCount)})
	}
	return out, nil
}

// GenreName возвращает название жанра или ErrNotFound.
func (s Service) GenreName(ctx context.Context, slug string) (string, error) {
	g, err := s.Q.GetGenreBySlug(ctx, slug)
	if err != nil {
		return "", notFound(err)
	}
	return i18n.PickContent(ctx, g.Name, g.NameEn), nil
}
