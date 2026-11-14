// Package home собирает данные главной из БД и превращает их в DTO.
package home

import (
	"context"
	"fmt"
	"strconv"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/rating"
	"goanime/internal/trending"
	"goanime/web/view"
)

const (
	latestEpisodes = 14 // две полные строки по 7 карточек на 1440 px (--card-min)
	featured       = 6
	newInCatalog   = 14
)

// Service загружает главную. Ratings — флаг ratings (ADR 0031): «Топ по оценкам» и средняя на карточках.
// Trending — флаг trending_auto (ADR 0040): блок «В тренде» вместо ручной подборки.
type Service struct {
	Q        *db.Queries
	Ratings  bool
	Trending bool
}

// Load возвращает DTO главной. Видны только опубликованные записи (фильтр в SQL).
// country — код страны зрителя (GeoIP) для прав на просмотр в автоматическом блоке.
func (s Service) Load(ctx context.Context, country string) (view.Home, error) {
	var h view.Home
	eps, err := s.Q.ListLatestEpisodes(ctx, latestEpisodes)
	if err != nil {
		return h, fmt.Errorf("latest episodes: %w", err)
	}
	for _, e := range eps {
		d, iso := "", ""
		if e.PublishedAt.Valid {
			d = e.PublishedAt.Time.Format("02.01.2006")
			iso = e.PublishedAt.Time.Format("2006-01-02")
		}
		h.LatestEpisodes = append(h.LatestEpisodes, view.EpisodeItem{AnimeSlug: e.AnimeSlug, AnimeTitle: i18n.Pick(ctx, e.AnimeTitle, e.AnimeTitleEn), Number: int(e.Number), Date: d, DateISO: iso, CoverURL: view.Cover(e.AnimeID, e.AnimeSlug)})
	}
	if err := s.loadFeatured(ctx, country, &h); err != nil {
		return h, err
	}
	ns, err := s.Q.ListLatestAnime(ctx, db.ListLatestAnimeParams{Limit: newInCatalog})
	if err != nil {
		return h, fmt.Errorf("new in catalog: %w", err)
	}
	for _, a := range ns {
		h.NewInCatalog = append(h.NewInCatalog, card(ctx, a.ID, a.Slug, a.Title, a.TitleEn, string(a.Kind), a.Year, a.AgeRating, string(a.ReleaseStatus)))
	}
	if s.Ratings {
		top, err := s.Q.ListTopRatedAnime(ctx, db.ListTopRatedAnimeParams{MinVotes: rating.MinTop, Lim: rating.TopLimit})
		if err != nil {
			return h, fmt.Errorf("top rated: %w", err)
		}
		for _, a := range top {
			c := card(ctx, a.ID, a.Slug, a.Title, a.TitleEn, string(a.Kind), a.Year, a.AgeRating, string(a.ReleaseStatus))
			sum := rating.Summary{Votes: int(a.Votes), Avg: a.AvgScore}
			c.Score, c.Votes = sum.Score(), sum.Votes
			h.TopRated = append(h.TopRated, c)
		}
		if err := rating.Fill(ctx, s.Q, h.Featured, h.NewInCatalog); err != nil {
			return h, err
		}
	}
	gs, err := s.Q.ListGenresWithCounts(ctx)
	if err != nil {
		return h, fmt.Errorf("genres: %w", err)
	}
	for _, g := range gs {
		h.Genres = append(h.Genres, view.Facet{Label: i18n.PickContent(ctx, g.Name, g.NameEn), URL: "/genres/" + g.Slug, Count: int(g.AnimeCount)})
	}
	ys, err := s.Q.ListYearsWithCounts(ctx)
	if err != nil {
		return h, fmt.Errorf("years: %w", err)
	}
	for _, y := range ys {
		v := strconv.Itoa(int(y.Year))
		h.Years = append(h.Years, view.Facet{Label: v, URL: "/years/" + v, Count: int(y.AnimeCount)})
	}
	ks, err := s.Q.ListKindsWithCounts(ctx)
	if err != nil {
		return h, fmt.Errorf("kinds: %w", err)
	}
	for _, k := range ks {
		h.Kinds = append(h.Kinds, view.Facet{Label: view.KindLabel(ctx, string(k.Kind)), URL: "/catalog?kind=" + string(k.Kind), Count: int(k.AnimeCount)})
	}
	return h, nil
}

func (s Service) loadFeatured(ctx context.Context, country string, h *view.Home) error {
	if s.Trending {
		h.FeaturedAuto = true
		rows, err := s.Q.ListTrendingAnime(ctx, db.ListTrendingAnimeParams{Country: country, Days: trending.PeriodDays, Lim: featured})
		if err != nil {
			return fmt.Errorf("trending: %w", err)
		}
		if len(rows) == 0 {
			fb, err := s.Q.ListLatestStreamableAnime(ctx, db.ListLatestStreamableAnimeParams{Country: country, Lim: featured})
			if err != nil {
				return fmt.Errorf("trending fallback: %w", err)
			}
			h.FeaturedFallback = true
			for _, a := range fb {
				h.Featured = append(h.Featured, card(ctx, a.ID, a.Slug, a.Title, a.TitleEn, string(a.Kind), a.Year, a.AgeRating, string(a.ReleaseStatus)))
			}
			return nil
		}
		for i, a := range rows {
			c := card(ctx, a.ID, a.Slug, a.Title, a.TitleEn, string(a.Kind), a.Year, a.AgeRating, string(a.ReleaseStatus))
			c.Badge = i18n.T(ctx, "home.badge_top", i+1)
			h.Featured = append(h.Featured, c)
		}
		return nil
	}
	fs, err := s.Q.ListFeaturedAnime(ctx, featured)
	if err != nil {
		return fmt.Errorf("featured: %w", err)
	}
	for _, a := range fs {
		c := card(ctx, a.ID, a.Slug, a.Title, a.TitleEn, string(a.Kind), a.Year, a.AgeRating, string(a.ReleaseStatus))
		if a.FeaturedRank.Valid && a.FeaturedRank.Int16 == 1 {
			c.Badge = i18n.T(ctx, "home.badge_top", 1)
		}
		h.Featured = append(h.Featured, c)
	}
	return nil
}

func card(ctx context.Context, id int64, slug, title, titleEn, kind string, year int16, age, release string) view.Card {
	return view.Card{ID: id, Slug: slug, Title: i18n.Pick(ctx, title, titleEn), KindLabel: view.KindLabel(ctx, kind), Year: int(year), AgeRating: age,
		Status: release, StatusLabel: view.ReleaseLabel(ctx, release), CoverURL: view.Cover(id, slug)}
}
