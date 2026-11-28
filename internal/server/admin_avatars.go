package server

// Премодерация аватаров зрителей (ADR 0076, флаг avatar_premoderation): очередь заявок для Admin и Moderator.
// Файлы заявок лежат в pending/ каталога аватаров и отдаются только этим маршрутом (сессия персонала с MFA).

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/poster"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// viewerAvatarMod — очередь и решения по аватарам (реализует viewer.Service).
type viewerAvatarMod interface {
	PendingAvatars(ctx context.Context) ([]viewer.PendingAvatar, error)
	ApproveAvatar(ctx context.Context, a viewer.Actor, userID int64, key string) (string, error)
	RejectAvatar(ctx context.Context, a viewer.Actor, userID int64, key, reason string) error
}

func avatarMod(d Deps) viewerAvatarMod {
	if p, ok := d.AdminViewers.(viewerAvatarMod); ok {
		return p
	}
	if p, ok := d.Viewers.(viewerAvatarMod); ok {
		return p
	}
	return nil
}

const adminAvatarPending = "/admin/avatars/pending/"

func registerAdminAvatars(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar,
	page func(string) view.Page,
) {
	if !k.vf.PublicProfiles || !k.vf.AvatarPremoderation || k.d.Avatars == nil {
		return
	}
	mod := avatarMod(k.d)
	if mod == nil {
		return
	}
	store := k.d.Avatars
	actor := func(c *echo.Context, s auth.Session) viewer.Actor {
		a := k.actor(c, s)
		return viewer.Actor{ID: a.ID, Name: a.Name, IP: a.IP}
	}
	e.GET("/admin/avatars", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, err := mod.PendingAvatars(ctx)
		if err != nil {
			return err
		}
		m := view.AdminAvatars{Bar: bar(c, s, "avatars"), Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")]}
		for _, r := range rows {
			m.Items = append(m.Items, view.AdminAvatar{
				UserID: r.UserID, Nickname: r.Nickname, Key: r.Key, ImageURL: adminAvatarPending + r.Key + poster.Ext,
				Since: fmtTime(r.At), HasApproved: r.HasApproved,
			})
		}
		return render(c, http.StatusOK, templates.AdminAvatarsPage(page("Аватары"), m))
	}), k.mw...)

	e.GET(adminAvatarPending+":key", h(func(c *echo.Context, _ auth.Session) error {
		name := c.Param("key")
		if len(name) != 32+len(poster.Ext) || name[32:] != poster.Ext {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		f, err := store.OpenPending(name[:32])
		if err != nil {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		hd := c.Response().Header()
		hd.Set("Content-Type", "image/webp")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Cross-Origin-Resource-Policy", "same-origin")
		hd.Set("Cache-Control", "private, no-store")
		http.ServeContent(c.Response(), c.Request(), "", st.ModTime(), f)
		return nil
	}), k.mw...)

	back := "/admin/avatars"
	e.POST("/admin/avatars/:id/approve", h(func(c *echo.Context, s auth.Session) error {
		uid, err := id(c, "id")
		if err != nil {
			return err
		}
		key := c.FormValue("key")
		if !poster.KeyRe.MatchString(key) {
			return redirect(c, back, "e", "avatar_stale")
		}
		// Сначала файл (rename pending → публичный каталог), затем БД; при сбое БД файл возвращается.
		if err := store.PromotePending(key); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return redirect(c, back, "e", "avatar_stale")
			}
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		old, err := mod.ApproveAvatar(ctx, actor(c, s), uid, key)
		if err != nil {
			if derr := store.DemotePending(key); derr != nil {
				slog.Error("avatar: откат публикации файла", "err", derr)
			}
			if errors.Is(err, viewer.ErrAvatarStale) {
				// Заявка заменена или обработана: файл без записи в БД не нужен.
				_ = store.RemovePending(key)
				return redirect(c, back, "e", "avatar_stale")
			}
			return err
		}
		if old != "" && old != key {
			if err := store.Remove(old); err != nil {
				slog.Warn("avatar: прежний файл не удалён", "err", err)
			}
		}
		return redirect(c, back, "ok", "avatar_approved")
	}), k.mw...)

	e.POST("/admin/avatars/:id/reject", h(func(c *echo.Context, s auth.Session) error {
		uid, err := id(c, "id")
		if err != nil {
			return err
		}
		key := c.FormValue("key")
		if !poster.KeyRe.MatchString(key) {
			return redirect(c, back, "e", "avatar_stale")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mod.RejectAvatar(ctx, actor(c, s), uid, key, c.FormValue("reason"))
		switch {
		case errors.Is(err, viewer.ErrAvatarReason):
			return redirect(c, back, "e", "avatar_reason")
		case errors.Is(err, viewer.ErrAvatarStale):
			return redirect(c, back, "e", "avatar_stale")
		case err != nil:
			return err
		}
		// Отклонённый файл удаляется; прежний одобренный аватар не тронут.
		if err := store.RemovePending(key); err != nil {
			slog.Warn("avatar: файл заявки не удалён", "err", fmt.Sprint(err))
		}
		return redirect(c, back, "ok", "avatar_rejected")
	}), k.mw...)
}
