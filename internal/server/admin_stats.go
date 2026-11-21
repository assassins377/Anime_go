package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/manage"
	"goanime/internal/viewstats"
	"goanime/web/templates"
	"goanime/web/view"
)

// ViewStats — ряды просмотров для админки (ADR 0060).
type ViewStats interface {
	Site(ctx context.Context, days int) (viewstats.Series, error)
	Anime(ctx context.Context, animeID int64, days int) (viewstats.Series, error)
}

func registerAdminStats(e *echo.Echo, k *adminKit) {
	if !k.d.Flags.Enabled("view_stats") || k.d.ViewStats == nil {
		return
	}
	h := func(f func(c *echo.Context, s auth.Session) error) echo.HandlerFunc {
		return k.withMFA(f)
	}
	page := func(title string) view.Page { return view.Page{Title: title, Flags: k.vf} }

	e.GET("/admin/stats", h(func(c *echo.Context, s auth.Session) error {
		days, err := viewstats.ParsePeriod(c.QueryParam("days"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		ser, err := k.d.ViewStats.Site(ctx, days)
		if err != nil {
			return err
		}
		v := adminViews(ser, fmt.Sprintf("/admin/stats.csv?days=%d", days), "/admin/stats")
		v.Caption = "Просмотры по дням (весь сайт)"
		return render(c, http.StatusOK, templates.AdminStats(page("Статистика просмотров"), view.AdminStats{
			Bar: k.bar(c, s, "stats"), Views: v,
		}))
	}), k.mw...)

	e.GET("/admin/stats.csv", h(func(c *echo.Context, s auth.Session) error {
		days, err := viewstats.ParsePeriod(c.QueryParam("days"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		ser, err := k.d.ViewStats.Site(ctx, days)
		if err != nil {
			return err
		}
		body, err := viewstats.CSVSite(ser)
		if err != nil {
			return err
		}
		return writeCSV(c, fmt.Sprintf("views-site-%dd.csv", days), body)
	}), k.mw...)

	e.GET("/admin/anime/:id/stats.csv", h(func(c *echo.Context, s auth.Session) error {
		if k.d.AdminCatalog == nil {
			return echo.NewHTTPError(http.StatusServiceUnavailable, "")
		}
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id < 1 || strconv.FormatInt(id, 10) != c.Param("id") {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		days, err := viewstats.ParsePeriod(c.QueryParam("days"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		a, _, err := k.d.AdminCatalog.Anime(ctx, id)
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		ser, err := k.d.ViewStats.Anime(ctx, id, days)
		if err != nil {
			return err
		}
		body, err := viewstats.CSVAnime(ser, a.Title, a.Slug)
		if err != nil {
			return err
		}
		name := fmt.Sprintf("views-%s-%dd.csv", a.Slug, days)
		return writeCSV(c, name, body)
	}), k.mw...)
}

func writeCSV(c *echo.Context, filename string, body []byte) error {
	h := c.Response().Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	return c.Blob(http.StatusOK, "text/csv; charset=utf-8", body)
}

func adminViews(s viewstats.Series, csvHref, base string) view.AdminViews {
	ch := viewstats.Layout(s)
	v := view.AdminViews{
		Days:    s.Days,
		Total:   s.Total,
		PeakDay: s.Peak.Day.Format("02.01.2006"),
		Peak:    s.Peak.Views,
		CSVHref: csvHref,
		Chart: view.AdminChart{
			ViewBox:   ch.ViewBox,
			BaselineY: ch.BaselineY,
			Bars:      make([]view.AdminChartBar, len(ch.Bars)),
			YTicks:    make([]view.AdminChartTick, len(ch.YTicks)),
			XTicks:    make([]view.AdminChartTick, len(ch.XTicks)),
		},
	}
	for i, b := range ch.Bars {
		v.Chart.Bars[i] = view.AdminChartBar{X: b.X, Y: b.Y, W: b.W, H: b.H, Label: b.Label, Value: b.Value}
	}
	for i, t := range ch.YTicks {
		v.Chart.YTicks[i] = view.AdminChartTick{X: t.X, Y: t.Y, Label: t.Label}
	}
	for i, t := range ch.XTicks {
		v.Chart.XTicks[i] = view.AdminChartTick{X: t.X, Y: t.Y, Label: t.Label}
	}
	for _, p := range s.Points {
		v.Points = append(v.Points, view.AdminViewPoint{Day: p.Day.Format("02.01.2006"), Views: p.Views})
	}
	for _, d := range viewstats.Periods {
		href := fmt.Sprintf("%s?days=%d", base, d)
		if base != "/admin/stats" {
			href += "#views"
		}
		v.Periods = append(v.Periods, view.AdminPeriod{
			Days: d, Label: fmt.Sprintf("%d дней", d), Href: href, Current: d == s.Days,
		})
	}
	return v
}
