package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/catalog"
	"goanime/internal/i18n"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// InAppNotifications — уведомления на сайте: колокольчик и список /account/notifications (ADR 0092).
type InAppNotifications interface {
	UnreadCount(ctx context.Context, userID int64) (int, error)
	ListNotifications(ctx context.Context, userID int64, page, perPage int, lang i18n.Lang) (items []view.NotificationItem, hasMore bool, err error)
	MarkRead(ctx context.Context, userID, id int64) error
	MarkAllRead(ctx context.Context, userID int64) error
}

const (
	notifPageSize = 20
	notifMaxPage  = 1000
	notifRPS      = 2
	notifBurst    = 20
	notifKeys     = 10000
)

func inAppNotificationsOn(vf view.Flags, d Deps) bool {
	return vf.InAppNotifications && d.Notifications != nil && d.Viewers != nil && d.Admin != nil
}

func registerInAppNotifications(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc) {
	if !inAppNotificationsOn(vf, d) {
		return
	}
	lim := ratelimit.New(notifRPS, notifBurst, notifKeys, nil)

	e.GET("/account/notifications", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fnotifications")
		}
		page := 1
		if raw := c.QueryParam("page"); raw != "" {
			n, valid := catalog.ParseIntStrict(raw, 1, notifMaxPage)
			if !valid {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			page = n
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		items, hasMore, err := d.Notifications.ListNotifications(ctx, s.UserID, page, notifPageSize, i18n.LangFrom(c.Request().Context()))
		if err != nil {
			return err
		}
		unread, err := d.Notifications.UnreadCount(ctx, s.UserID)
		if err != nil {
			return err
		}
		notice := ""
		switch c.QueryParam("ok") {
		case "read":
			notice = lt(c, "notif.notice_read")
		case "read_all":
			notice = lt(c, "notif.notice_read_all")
		}
		m := view.AccountNotifications{
			CSRF:    viewerCSRFToken(c),
			Notice:  notice,
			Unread:  unread,
			Page:    page,
			HasPrev: page > 1,
			HasNext: hasMore,
			Items:   items,
		}
		pg := view.Page{Title: lt(c, "page.notifications"), Flags: vf, Section: "account"}
		pg.Viewer = adminDisplayName(s)
		return render(c, http.StatusOK, templates.AccountNotificationsPage(pg, m))
	}, mw...)

	// read-all регистрируется вместе с :id/read; Echo различает литеральный сегмент и :id/read.
	e.POST("/account/notifications/read-all", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fnotifications")
		}
		if ok, wait := lim.Allow(fmt.Sprintf("na:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := d.Notifications.MarkAllRead(ctx, s.UserID); err != nil {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account/notifications?ok=read_all")
	}, mw...)

	e.POST("/account/notifications/:id/read", func(c *echo.Context) error {
		id, valid := parsePositiveInt64(c.Param("id"))
		if !valid {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login?next=%2Faccount%2Fnotifications")
		}
		if ok, wait := lim.Allow(fmt.Sprintf("nr:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return echo.NewHTTPError(http.StatusTooManyRequests, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
		defer cancel()
		if err := d.Notifications.MarkRead(ctx, s.UserID, id); err != nil {
			return err
		}
		dest := "/account/notifications?ok=read"
		if raw := c.FormValue("page"); raw != "" {
			if p, okp := catalog.ParseIntStrict(raw, 2, notifMaxPage); okp {
				dest = "/account/notifications?page=" + strconv.Itoa(p) + "&ok=read"
			}
		}
		return c.Redirect(http.StatusSeeOther, dest)
	}, mw...)
}

func parsePositiveInt64(raw string) (int64, bool) {
	if raw == "" || len(raw) > 19 {
		return 0, false
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < '0' || raw[i] > '9' {
			return 0, false
		}
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

func fillAccountNotifications(c *echo.Context, d Deps, vf view.Flags, userID int64, h *view.AccountHome) {
	if !inAppNotificationsOn(vf, d) {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
	defer cancel()
	n, err := d.Notifications.UnreadCount(ctx, userID)
	if err != nil {
		slog.Error("account unread notifications", "err", err)
		return
	}
	h.UnreadNotifications = n
}
