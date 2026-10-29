// Package server wires HTTP routes and middleware.
package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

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

// Deps — зависимости сервера. DB и Home могут быть nil (тесты, запуск без БД).
type Deps struct {
	BodyLimit string
	DB        Pinger
	Home      HomeLoader
	Flags     flags.File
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
	vf := ViewFlags(d.Flags)
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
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
			var err error
			if h, err = d.Home.Load(ctx); err != nil {
				return err // → 500 без деталей
			}
		}
		return render(c, http.StatusOK, templates.Home(view.Page{Title: "Главная", Flags: vf}, h))
	})
	e.Static("/static", "web/static")
	return e
}

func render(c echo.Context, code int, t templ.Component) error {
	c.Response().Header().Set(echo.HeaderContentType, echo.MIMETextHTMLCharsetUTF8)
	c.Response().WriteHeader(code)
	return t.Render(c.Request().Context(), c.Response())
}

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
		if c.Request().Method == http.MethodHead {
			_ = c.NoContent(code)
			return
		}
		_ = render(c, code, templates.Error(view.Page{Title: title, Flags: vf}, code, msg))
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
