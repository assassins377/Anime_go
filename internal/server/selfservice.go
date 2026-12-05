package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/poster"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// ViewerSelfService — выгрузка своих данных и удаление аккаунта (ADR 0087). Владелец — только из токена
// сессии; нужен текущий пароль. Реализует viewer.Service.
type ViewerSelfService interface {
	ExportData(ctx context.Context, tok, password string) (viewer.Export, error)
	DeleteSelf(ctx context.Context, tok, password, confirm string) (viewer.Deleted, error)
	HasActiveSanction(ctx context.Context, viewerID int64) (bool, error)
}

const (
	selfServiceRPS   = 0.1 // 1 запрос в 10 с на аккаунт; запас 5
	selfServiceBurst = 5
	selfServiceKeys  = 10000
	// deletedPath — страница после удаления аккаунта.
	deletedPath = "/account/deleted"
)

func selfServiceOf(d Deps) ViewerSelfService {
	if d.SelfService != nil {
		return d.SelfService
	}
	if s, ok := d.Viewers.(ViewerSelfService); ok {
		return s
	}
	return nil
}

func selfServiceOn(vf view.Flags, d Deps) bool {
	return vf.AccountSelfService && d.Viewers != nil && d.Admin != nil && selfServiceOf(d) != nil
}

// registerSelfService — /account/export, /account/delete, /account/deleted (ADR 0087); только при флаге
// account_self_service. Все POST — Origin/Fetch Metadata, CSRF, no-store (mw), сессия и текущий пароль.
func registerSelfService(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc,
	showHome func(*echo.Context, int, viewer.Session, view.AccountHome) error) {
	if !selfServiceOn(vf, d) {
		return
	}
	svc := selfServiceOf(d)
	lim := ratelimit.New(selfServiceRPS, selfServiceBurst, selfServiceKeys, nil)
	cookie := viewerCookieName(d.SecureCookies)
	linkName := viewerLinkDev
	if d.SecureCookies {
		linkName = viewerLinkSecure
	}
	token := func(c *echo.Context) string {
		if ck, err := c.Cookie(cookie); err == nil {
			return ck.Value
		}
		return ""
	}
	clear := func(c *echo.Context) {
		for _, n := range []struct{ name, path string }{{cookie, "/"}, {linkName, "/"}, {viewerCSRFCookie, "/account"}} {
			c.SetCookie(&http.Cookie{Name: n.name, Value: "", Path: n.path, MaxAge: -1, HttpOnly: true, Secure: d.SecureCookies, SameSite: http.SameSiteLaxMode})
		}
	}
	allow := func(c *echo.Context, s viewer.Session) bool {
		ok, wait := lim.Allow(fmt.Sprintf("self:%d", s.UserID))
		if !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
		}
		return ok
	}
	showDelete := func(c *echo.Context, code int, s viewer.Session, m view.AccountDelete) error {
		m.CSRF, m.Contact = viewerCSRFToken(c), d.ContactEmail
		m.NoPassword = noPassword(c, d, token(c))
		pg := view.Page{Title: lt(c, "page.account_delete"), Flags: vf, Viewer: displayName(c, s)}
		return render(c, code, templates.AccountDeletePage(pg, m))
	}
	login := func(c *echo.Context) error { return c.Redirect(http.StatusSeeOther, "/account/login") }

	e.POST("/account/export", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return login(c)
		}
		if !allow(c, s) {
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 20*time.Second)
		defer cancel()
		ex, err := svc.ExportData(ctx, token(c), c.FormValue("password"))
		switch {
		case errors.Is(err, viewer.ErrNoSession):
			return login(c)
		case errors.Is(err, viewer.ErrExportLimit):
			c.Response().Header().Set("Retry-After", "3600")
			return showHome(c, http.StatusTooManyRequests, s, view.AccountHome{Error: lt(c, "error.export_throttle")})
		case errors.Is(err, viewer.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return showHome(c, http.StatusTooManyRequests, s, view.AccountHome{Error: lt(c, "notice.too_many")})
		case errors.Is(err, viewer.ErrInvalid):
			return showHome(c, http.StatusUnauthorized, s, view.AccountHome{Error: lt(c, "error.current_password")})
		case errors.Is(err, viewer.ErrReauthStale):
			return showHome(c, http.StatusForbidden, s, view.AccountHome{Error: lt(c, "oauth.err_stale")})
		case err != nil:
			return err
		}
		var buf bytes.Buffer
		err = viewer.WriteExportZip(&buf, ex, func(key string, pending bool) (io.ReadCloser, error) {
			if d.Avatars == nil || d.Avatars.Root == nil {
				return nil, errors.New("нет хранилища")
			}
			if pending {
				return d.Avatars.OpenPending(key)
			}
			if !poster.KeyRe.MatchString(key) {
				return nil, errors.New("ключ")
			}
			return d.Avatars.Root.Open(key + poster.Ext)
		})
		if err != nil {
			return err
		}
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Pragma", "no-cache")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Robots-Tag", "noindex, nofollow")
		h.Set("Content-Disposition", `attachment; filename="hentaiplus-data-`+ex.At.Format("20060102")+`.zip"`)
		slog.Info("viewer data export", "bytes", buf.Len())
		return c.Blob(http.StatusOK, "application/zip", buf.Bytes())
	}, mw...)

	e.GET("/account/delete", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fdelete")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		has, err := svc.HasActiveSanction(ctx, s.UserID)
		if err != nil {
			return err
		}
		return showDelete(c, http.StatusOK, s, view.AccountDelete{Sanctioned: has})
	}, mw...)

	e.POST("/account/delete", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return login(c)
		}
		if !allow(c, s) {
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 15*time.Second)
		defer cancel()
		res, err := svc.DeleteSelf(ctx, token(c), c.FormValue("password"), c.FormValue("confirm"))
		switch {
		case errors.Is(err, viewer.ErrNoSession):
			return login(c)
		case errors.Is(err, viewer.ErrConfirm):
			return showDelete(c, http.StatusUnprocessableEntity, s, view.AccountDelete{Error: lt(c, "error.confirm_word")})
		case errors.Is(err, viewer.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return showDelete(c, http.StatusTooManyRequests, s, view.AccountDelete{Error: lt(c, "notice.too_many")})
		case errors.Is(err, viewer.ErrInvalid):
			return showDelete(c, http.StatusUnauthorized, s, view.AccountDelete{Error: lt(c, "error.current_password")})
		case errors.Is(err, viewer.ErrReauthStale):
			return showDelete(c, http.StatusForbidden, s, view.AccountDelete{Error: lt(c, "oauth.err_stale")})
		case errors.Is(err, viewer.ErrSanctioned):
			return showDelete(c, http.StatusForbidden, s, view.AccountDelete{Sanctioned: true})
		case err != nil:
			return err
		}
		// Файлы аватара удаляем сразу (публичный URL отдаёт файл без обращения к БД); запасной путь — avatars-gc.
		if d.Avatars != nil {
			if res.AvatarKey != "" {
				_ = d.Avatars.Remove(res.AvatarKey)
			}
			if res.AvatarPendingKey != "" {
				_ = d.Avatars.RemovePending(res.AvatarPendingKey)
			}
		}
		clear(c)
		slog.Info("viewer self delete")
		return c.Redirect(http.StatusSeeOther, deletedPath)
	}, mw...)

	e.GET(deletedPath, func(c *echo.Context) error {
		pg := view.Page{Title: lt(c, "page.account_deleted"), Flags: vf}
		return render(c, http.StatusOK, templates.AccountDeletedPage(pg))
	}, mw...)
}
