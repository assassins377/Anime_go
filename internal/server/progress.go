package server

// Продолжение просмотра и история (L3, этап 2; ADR 0017).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// WatchHistory — прогресс и история зрителя (реализует viewer.Service). Владелец — только из токена сессии.
type WatchHistory interface {
	SaveProgress(ctx context.Context, tok string, episodeID int64, pos, dur int, country string) error
	Progress(ctx context.Context, tok string, episodeID int64) (pos, dur int, err error)
	History(ctx context.Context, tok string) ([]viewer.HistoryItem, error)
	ClearHistory(ctx context.Context, tok string) (int64, error)
	ContinueWatching(ctx context.Context, tok, country string) ([]viewer.ContinueItem, error)
	HideProgress(ctx context.Context, tok string, episodeID int64) error
}

// ProgressPrefix — POST /account/progress/<id эпизода> (из player.js).
const ProgressPrefix = "/account/progress/"

// progressHeader — обязательный заголовок запроса сохранения: из чужого сайта его нельзя
// поставить без CORS preflight, а preflight сервер не разрешает (защита от CSRF без токена в форме).
const progressHeader = "X-HP-Progress"

// strictSameOrigin — Origin обязателен и совпадает с сайтом; Sec-Fetch-Site, если есть, — same-origin.
func strictSameOrigin(r *http.Request, baseURL string) bool {
	if s := r.Header.Get("Sec-Fetch-Site"); s != "" && s != "same-origin" {
		return false
	}
	u, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || u.Host == "" {
		return false
	}
	if u.Host == r.Host {
		return true
	}
	b, err := url.Parse(baseURL)
	return err == nil && b.Host != "" && u.Scheme+"://"+u.Host == b.Scheme+"://"+b.Host
}

func viewerToken(c *echo.Context, d Deps) string {
	if ck, err := c.Cookie(viewerCookieName(d.SecureCookies)); err == nil {
		return ck.Value
	}
	return ""
}

// registerProgress — сохранение позиции (JSON-клиент player.js) и страница истории.
// mw — общий набор /account (no-store, Origin, CSRF) для формы очистки.
func registerProgress(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc, csrfTok func(*echo.Context) string) {
	w := d.Watch
	if w == nil {
		return
	}
	e.POST(ProgressPrefix+":episode", func(c *echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		req := c.Request()
		if !strictSameOrigin(req, d.BaseURL) || req.Header.Get(progressHeader) != "1" {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		if !playbackOn(d) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		s, ok := viewerSession(c, d)
		// Как выдача HLS (viewerOK): неподтверждённый зритель видео не смотрит и прогресс не пишет.
		if !ok || !s.Confirmed {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		if l := d.HLSLimiter; l != nil {
			if ok, wait := l.Allow(fmt.Sprintf("p:%d", s.UserID)); !ok {
				h.Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
		}
		id, err := strconv.ParseInt(c.Param("episode"), 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != c.Param("episode") {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		pos, err1 := strconv.Atoi(c.FormValue("pos"))
		dur, err2 := strconv.Atoi(c.FormValue("dur"))
		if err1 != nil || err2 != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
		defer cancel()
		switch err := w.SaveProgress(ctx, viewerToken(c, d), id, pos, dur, viewerCountry(req, d)); {
		case errors.Is(err, viewer.ErrProgress):
			return echo.NewHTTPError(http.StatusBadRequest, "")
		case errors.Is(err, viewer.ErrNotFound):
			return echo.NewHTTPError(http.StatusNotFound, "")
		case errors.Is(err, viewer.ErrNoSession):
			return echo.NewHTTPError(http.StatusForbidden, "")
		case err != nil:
			return err
		}
		return c.NoContent(http.StatusNoContent)
	})

	show := func(c *echo.Context, s viewer.Session, notice string) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		items, err := w.History(ctx, viewerToken(c, d))
		if errors.Is(err, viewer.ErrNoSession) {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		if err != nil {
			return err
		}
		hp := view.HistoryPage{CSRF: csrfTok(c), Notice: notice}
		for _, it := range items {
			hp.Items = append(hp.Items, view.HistoryItem{
				URL:     fmt.Sprintf("/anime/%s/episodes/%d", it.AnimeSlug, it.Number),
				Title:   it.AnimeTitle,
				Number:  it.Number,
				Percent: viewer.Percent(it.Position, it.Duration),
				At:      view.Clock(it.Position),
				Done:    it.Duration > 0 && viewer.ResumeAt(it.Position, it.Duration) == 0 && it.Position >= 10,
				When:    it.Updated.UTC().Format("02.01.2006 15:04"),
			})
		}
		pg := view.Page{Title: lt(c, "page.history"), Flags: vf, Viewer: displayName(c, s)}
		return render(c, http.StatusOK, templates.HistoryPage(pg, hp))
	}
	e.GET("/account/history", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fhistory")
		}
		notice := ""
		if c.QueryParam("ok") == "cleared" {
			notice = lt(c, "notice.history_cleared")
		}
		return show(c, s, notice)
	}, mw...)
	e.POST("/account/history/clear", func(c *echo.Context) error {
		if _, ok := viewerSession(c, d); !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if _, err := w.ClearHistory(ctx, viewerToken(c, d)); err != nil && !errors.Is(err, viewer.ErrNoSession) {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account/history?ok=cleared")
	}, mw...)

	// «Убрать» на главной: скрывает карточку, прогресс и историю оставляет (ADR 0030).
	e.POST("/account/continue/:episode", func(c *echo.Context) error {
		if _, ok := viewerSession(c, d); !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		id, err := strconv.ParseInt(c.Param("episode"), 10, 64)
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != c.Param("episode") {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := w.HideProgress(ctx, viewerToken(c, d), id); err != nil && !errors.Is(err, viewer.ErrNoSession) {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/")
	}, mw...)
}

// resumeFor — позиция продолжения для зрителя (не администратора); ошибка — с начала.
func resumeFor(c *echo.Context, d Deps, episodeID int64) (resume int, save string) {
	if d.Watch == nil {
		return 0, ""
	}
	s, ok := viewerSession(c, d)
	if !ok {
		return 0, ""
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	pos, dur, err := d.Watch.Progress(ctx, viewerToken(c, d), episodeID)
	save = ""
	if s.RememberProgress {
		save = ProgressPrefix + strconv.FormatInt(episodeID, 10)
	}
	if err != nil {
		return 0, save
	}
	return viewer.ResumeAt(pos, dur), save
}

// fillContinue добавляет на главную незавершённые серии текущего зрителя.
// personalized — ответ зависит от сессии и не должен попадать в общий кэш.
func fillContinue(c *echo.Context, d Deps, h *view.Home) (personalized bool) {
	s, ok := viewerSession(c, d)
	if !ok {
		return false
	}
	if !s.Confirmed || !s.ShowContinue || d.Watch == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
	defer cancel()
	items, err := d.Watch.ContinueWatching(ctx, viewerToken(c, d), viewerCountry(c.Request(), d))
	if err != nil {
		if !errors.Is(err, viewer.ErrNoSession) {
			slog.Error("home: continue watching", "err", err)
		}
		return true
	}
	for _, it := range items {
		h.Continue = append(h.Continue, view.ContinueItem{
			EpisodeID:  it.EpisodeID,
			AnimeTitle: it.AnimeTitle,
			Number:     it.Number,
			Percent:    viewer.Percent(it.Position, it.Duration),
			CoverURL:   view.Cover(it.AnimeID, it.AnimeSlug),
			URL:        fmt.Sprintf("/anime/%s/episodes/%d", it.AnimeSlug, it.Number),
		})
	}
	return true
}

func setHomeCache(c *echo.Context, personalized, trendingAuto bool) {
	h := c.Response().Header()
	h.Add("Vary", "Cookie")
	switch {
	case personalized:
		h.Set("Cache-Control", "private, no-store")
	case trendingAuto:
		// Состав «В тренде» зависит от страны (GeoIP), а не от cookie — общий кэш отдать нельзя (ADR 0040).
		h.Set("Cache-Control", "private, max-age=60")
	default:
		h.Set("Cache-Control", "public, max-age=60")
	}
}
