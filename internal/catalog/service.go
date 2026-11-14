package catalog

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/rating"
	"goanime/web/view"
)

// Service загружает страницы каталога и поиска из БД.
type Service struct {
	Q *db.Queries
	// Facets — общий кэш фильтров (nil — без кэша).
	Facets *FacetCache
	// Ratings — флаг ratings (ADR 0031): средняя на карточках и странице тайтла.
	Ratings bool
}

func (s Service) loadFacets(ctx context.Context) (Facets, error) {
	var f Facets
	var err error
	if f.Genres, err = s.Q.ListGenresWithCounts(ctx); err != nil {
		return f, fmt.Errorf("genres: %w", err)
	}
	if f.Years, err = s.Q.ListYearsWithCounts(ctx); err != nil {
		return f, fmt.Errorf("years: %w", err)
	}
	return f, nil
}

// List возвращает DTO страницы списка. Видны только опубликованные записи (фильтр в SQL).
func (s Service) List(ctx context.Context, q Query) (view.Listing, error) {
	var l view.Listing
	f := db.CountCatalogParams{}
	if q.Kind != "" {
		f.Kind = db.NullAnimeKind{AnimeKind: db.AnimeKind(q.Kind), Valid: true}
	}
	if q.Status != "" {
		f.Release = db.NullReleaseStatus{ReleaseStatus: db.ReleaseStatus(q.Status), Valid: true}
	}
	if q.Year != 0 {
		f.Year = pgtype.Int2{Int16: int16(q.Year), Valid: true}
	}
	if q.Genre != "" {
		f.GenreSlug = pgtype.Text{String: q.Genre, Valid: true}
	}
	if q.Q != "" {
		f.Q = pgtype.Text{String: SearchPattern(q.Q), Valid: true}
		f.QAlt = pgtype.Text{String: AltSearchPattern(q.Q), Valid: true}
	}
	ApplySortFlag(&q, s.Ratings)
	total, err := s.Q.CountCatalog(ctx, f)
	if err != nil {
		return l, fmt.Errorf("count catalog: %w", err)
	}
	rows, err := s.Q.ListCatalog(ctx, db.ListCatalogParams{
		Kind: f.Kind, Year: f.Year, Release: f.Release, GenreSlug: f.GenreSlug, Q: f.Q, QAlt: f.QAlt,
		Sort: q.Sort, SortEn: i18n.SortTitleEN(ctx), MinShown: int32(rating.MinShown), Lim: int32(q.Limit()), Off: int32(q.Offset()),
	})
	if err != nil {
		return l, fmt.Errorf("list catalog: %w", err)
	}
	for _, a := range rows {
		l.Cards = append(l.Cards, view.Card{ID: a.ID, Slug: a.Slug, Title: i18n.Pick(ctx, a.Title, a.TitleEn), KindLabel: view.KindLabel(ctx, string(a.Kind)),
			Year: int(a.Year), AgeRating: a.AgeRating, Status: string(a.ReleaseStatus), StatusLabel: view.ReleaseLabel(ctx, string(a.ReleaseStatus)), CoverURL: view.Cover(a.ID, a.Slug)})
	}
	l.Total = int(total)
	if s.Ratings {
		if err := rating.Fill(ctx, s.Q, l.Cards); err != nil {
			return l, err
		}
	}
	fc, err := s.Facets.Get(ctx, s.loadFacets)
	if err != nil {
		return l, err
	}
	gs, ys := fc.Genres, fc.Years
	for _, g := range gs {
		l.GenreOptions = append(l.GenreOptions, view.Option{Value: g.Slug, Label: i18n.PickContent(ctx, g.Name, g.NameEn), Selected: g.Slug == q.Genre})
	}
	for _, y := range ys {
		v := strconv.Itoa(int(y.Year))
		l.YearOptions = append(l.YearOptions, view.Option{Value: v, Label: v, Selected: int(y.Year) == q.Year})
	}
	return l, nil
}
