// Package viewstats собирает ряды суточных просмотров для админки (ADR 0060).
package viewstats

import (
	"context"
	"errors"
	"strconv"
	"time"

	"goanime/internal/db"
)

// Periods — допустимые окна, в календарных сутках UTC (включая сегодня).
var Periods = []int{7, 30, 90}

const (
	// DefaultPeriod — окно, если параметр days не задан.
	DefaultPeriod = 30
	// EventRetainDays — сырые anime_view_events, как в ADR 0040.
	EventRetainDays = 30
	// DailyRetainDays — хранение anime_view_daily, чтобы окно 90 дней могло заполниться.
	DailyRetainDays = 90
)

// ErrBadPeriod — days не из Periods (пустое значение обрабатывает ParsePeriod как DefaultPeriod).
var ErrBadPeriod = errors.New("неизвестный период статистики")

// Point — один календарный день UTC и сумма просмотров за него.
type Point struct {
	Day   time.Time
	Views int64
}

// Series — полный ряд за окно (включая дни с нулём) и итог.
type Series struct {
	Days   int
	Total  int64
	Peak   Point
	Points []Point
}

// ParsePeriod разбирает query-параметр days: пустой → DefaultPeriod, иначе только 7, 30 или 90.
func ParsePeriod(s string) (int, error) {
	if s == "" {
		return DefaultPeriod, nil
	}
	for _, p := range Periods {
		if s == strconv.Itoa(p) {
			return p, nil
		}
	}
	return 0, ErrBadPeriod
}

// TodayUTC — текущая календарная дата UTC (без времени).
func TodayUTC() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// Fill строит непрерывный ряд длиной days, заканчивающийся на today (UTC-дата).
// Дни из rows вне окна отбрасываются; пропуски заполняются нулём.
func Fill(today time.Time, days int, rows []Point) Series {
	today = dateUTC(today)
	if days < 1 {
		days = DefaultPeriod
	}
	start := today.AddDate(0, 0, -(days - 1))
	by := make(map[string]int64, len(rows))
	for _, r := range rows {
		d := dateUTC(r.Day)
		if d.Before(start) || d.After(today) {
			continue
		}
		by[d.Format("2006-01-02")] += r.Views
	}
	s := Series{Days: days, Points: make([]Point, 0, days)}
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		v := by[d.Format("2006-01-02")]
		p := Point{Day: d, Views: v}
		s.Points = append(s.Points, p)
		s.Total += v
		if s.Peak.Day.IsZero() || p.Views > s.Peak.Views {
			s.Peak = p
		}
	}
	return s
}

func dateUTC(t time.Time) time.Time {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
}

// Store — чтение суточных агрегатов.
type Store interface {
	ListSiteViewDaily(ctx context.Context, days int32) ([]db.ListSiteViewDailyRow, error)
	ListAnimeViewDaily(ctx context.Context, arg db.ListAnimeViewDailyParams) ([]db.ListAnimeViewDailyRow, error)
}

// Service читает агрегаты и дополняет нулями дни окна.
type Service struct {
	Q Store
}

// Site возвращает итог по сайту за days суток.
func (s Service) Site(ctx context.Context, days int) (Series, error) {
	rows, err := s.Q.ListSiteViewDaily(ctx, int32(days))
	if err != nil {
		return Series{}, err
	}
	pts := make([]Point, 0, len(rows))
	for _, r := range rows {
		if !r.Day.Valid {
			continue
		}
		pts = append(pts, Point{Day: dateUTC(r.Day.Time), Views: int64(r.Views)})
	}
	return Fill(TodayUTC(), days, pts), nil
}

// Anime возвращает ряд одного тайтла за days суток.
func (s Service) Anime(ctx context.Context, animeID int64, days int) (Series, error) {
	rows, err := s.Q.ListAnimeViewDaily(ctx, db.ListAnimeViewDailyParams{AnimeID: animeID, Days: int32(days)})
	if err != nil {
		return Series{}, err
	}
	pts := make([]Point, 0, len(rows))
	for _, r := range rows {
		if !r.Day.Valid {
			continue
		}
		pts = append(pts, Point{Day: dateUTC(r.Day.Time), Views: int64(r.Views)})
	}
	return Fill(TodayUTC(), days, pts), nil
}
