// Package server wires HTTP routes and middleware.
package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"goanime/internal/catalog"
	"goanime/internal/flags"
	"goanime/web/templates"
	"goanime/web/view"
)

// Pinger checks database availability.
type Pinger interface {
	Ping(ctx context.Context) error
}

// HomeLoader возвращает DTO главной.
type HomeLoader interface {
	Load(ctx context.Context) (view.Home, error)
}

// CatalogLoader возвращает данные каталога/поиска по проверенному запросу.
type CatalogLoader interface {
	List(ctx context.Context, q catalog.Query) (view.Listing, error)
}

// Deps — зависимости сервера. DB и Home могут быть nil (тесты, запуск без БД).
type Deps struct {
	BodyLimit string
	DB        Pinger
	Home      HomeLoader
	Catalog   CatalogLoader
	Flags     flags.File
	StaticDir string // по умолчанию web/static
}

// ViewFlags переводит config/flags.yaml в флаги шаблонов.
func ViewFlags(f flags.File) view.Flags {
	return view.Flags{
		SiteNotice: f.Enabled("site_notice"),
		AuthUI:     f.Enabled("auth_ui"),
		Feedback:   f.Enabled("feedback"),
		I18nEN:     f.Enabled("i18n_en"),
		Articles:   f.Enabled("articles"),
		Ratings:    f.Enabled("ratings"),
	}
}

// New builds the Echo instance.
func New(d Deps) *echo.Echo {
	if d.BodyLimit == "" {
		d.BodyLimit = "1M"
	}
	if d.StaticDir == "" {
		d.StaticDir = "web/static"
	}
	vf := ViewFlags(d.Flags)
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.Pre(headAsGet)
	e.Use(middleware.Recover())
	e.Use(middleware.BodyLimit(d.BodyLimit))
	e.Use(securityHeaders)
	e.HTTPErrorHandler = errorHandler(vf)

	e.GET("/livez", func(c echo.Context) error {
		return c.String(http.StatusOK, "ok")
	})
	e.GET("/readyz", func(c echo.Context) error {
		if d.DB == nil {
			return c.String(http.StatusServiceUnavailable, "db not configured")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := d.DB.Ping(ctx); err != nil {
			c.Logger().Error("readyz: db ping failed")
			return c.String(http.StatusServiceUnavailable, "db unavailable")
		}
		return c.String(http.StatusOK, "ok")
	})
	e.GET("/", func(c echo.Context) error {
		var h view.Home
		if d.Home != nil {
			ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
			defer cancel()
			loaded, err := d.Home.Load(ctx)
			if err != nil {
				// БД недоступна или схема не применена: пустая главная (200), ошибка в лог; /readyz отдаёт 503.
				slog.Error("home: load failed, rendering empty home", "err", err)
			} else {
				h = loaded
			}
		}
		return render(c, http.StatusOK, templates.Home(view.Page{Title: "Главная", Flags: vf}, h))
	})
	listing := func(action, title string) echo.HandlerFunc {
		return func(c echo.Context) error {
			q, err := catalog.Parse(c.QueryParams())
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest)
			}
			var l view.Listing
			if d.Catalog != nil && !(action == "/search" && q.Q == "") {
				ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
				defer cancel()
				if l, err = d.Catalog.List(ctx, q); err != nil {
					return err // → 500 без деталей
				}
			}
			return render(c, http.StatusOK, templates.Catalog(view.Page{Title: title, Flags: vf}, catalog.BuildPage(action, q, l)))
		}
	}
	e.GET("/catalog", listing("/catalog", "Каталог"))
	e.GET("/search", listing("/search", "Поиск"))
	e.Static("/static", d.StaticDir)
	return e
}

func render(c echo.Context, code int, t templ.Component) error {
	// Рендер в буфер: ошибка шаблона превращается в 500, а не в обрезанную страницу с 200.
	var buf bytes.Buffer
	if err := t.Render(c.Request().Context(), &buf); err != nil {
		return err
	}
	return c.HTMLBlob(code, buf.Bytes())
}

// headAsGet обслуживает HEAD обработчиками GET без тела ответа (мониторинг, краулеры, кэши).
func headAsGet(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		r := c.Request()
		if r.Method == http.MethodHead {
			r.Method = http.MethodGet
			c.Response().Writer = headWriter{c.Response().Writer}
		}
		return next(c)
	}
}

type headWriter struct{ http.ResponseWriter }

func (w headWriter) Write(b []byte) (int, error) { return len(b), nil }

// errorHandler отдаёт HTML-страницы 404/405/500 без внутренних деталей.
func errorHandler(vf view.Flags) echo.HTTPErrorHandler {
	return func(err error, c echo.Context) {
		if c.Response().Committed {
			return
		}
		code := http.StatusInternalServerError
		var he *echo.HTTPError
		if errors.As(err, &he) {
			code = he.Code
		}
		title, msg := "Ошибка сервера", "Что-то пошло не так. Попробуйте позже."
		switch code {
		case http.StatusNotFound:
			title, msg = "Страница не найдена", "Такой страницы нет или она недоступна."
		case http.StatusMethodNotAllowed:
			title, msg = "Метод не разрешён", "Этот запрос не поддерживается."
		case http.StatusBadRequest:
			title, msg = "Неверный запрос", "Проверьте параметры запроса."
		case http.StatusRequestEntityTooLarge:
			title, msg = "Слишком большой запрос", "Размер запроса превышает лимит."
		}
		if code >= 500 {
			slog.Error("request failed", "path", c.Path(), "err", err)
		}
		if err := render(c, code, templates.Error(view.Page{Title: title, Flags: vf}, code, msg)); err != nil {
			slog.Error("error page render failed", "err", err)
			_ = c.String(code, title)
		}
	}
}

func securityHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("X-Frame-Options", "DENY")
		return next(c)
	}
}
