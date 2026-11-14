package viewer

// Оценки тайтлов (L4, флаг ratings; ADR 0031). Владелец — только из токена сессии: slug и оценка
// из формы используются вместе с user_id сессии, чужую оценку изменить или снять нельзя.

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
	"goanime/internal/geoip"
	"goanime/internal/rating"
)

var (
	// ErrScore — оценка вне шкалы.
	ErrScore = errors.New("viewer: неверная оценка")
	// ErrUnconfirmed — адрес не подтверждён: оценивать нельзя (как просмотр HLS).
	ErrUnconfirmed = errors.New("viewer: адрес не подтверждён")
)

// RateAnime ставит или меняет свою оценку тайтла (score 1–5); score 0 — «Снять оценку».
// ErrNotFound — тайтл не опубликован или его сейчас нельзя смотреть из страны зрителя
// (country — код локальной GeoIP-базы или "", ADR 0022). Снять свою оценку можно всегда.
func (s Service) RateAnime(ctx context.Context, tok, slug string, score int, country string) error {
	if score != 0 && (score < rating.Min || score > rating.Max) {
		return ErrScore
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	if !se.Confirmed {
		return ErrUnconfirmed
	}
	if score != 0 && s.Sanctions != nil {
		ok, err := s.Sanctions.Has(ctx, se.UserID, "ratings")
		if err != nil {
			return err
		}
		if ok {
			return ErrRatingRestricted
		}
	}
	q := db.New(s.DB)
	if score == 0 {
		_, err := q.DeleteAnimeRating(ctx, db.DeleteAnimeRatingParams{UserID: se.UserID, Slug: slug})
		return err
	}
	n, err := q.UpsertAnimeRating(ctx, db.UpsertAnimeRatingParams{UserID: se.UserID, Score: int16(score), Slug: slug, Country: geoip.Code(country)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AnimeRating — своя оценка тайтла (0 — нет) и можно ли его сейчас оценивать.
// ErrNotFound — тайтл не опубликован.
func (s Service) AnimeRating(ctx context.Context, tok string, animeID int64, country string) (mine int, allowed bool, err error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return 0, false, err
	}
	r, err := db.New(s.DB).GetAnimeRatingState(ctx, db.GetAnimeRatingStateParams{UserID: se.UserID, Country: geoip.Code(country), AnimeID: animeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, ErrNotFound
	}
	if err != nil {
		return 0, false, err
	}
	return int(r.Mine), r.Allowed, nil
}
