package server

// Публичные профили зрителей (ADR 0054, флаг public_profiles).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/avatar"
	"goanime/internal/poster"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

const (
	AvatarPrefix  = "/media/avatars/"
	avatarBodyMax = avatar.MaxBytes + 64<<10
	profileRPS    = 1.0 / 3
	profileBurst  = 10
	profileKeys   = 10000
	avatarRPS     = 1.0 / 10
	avatarBurst   = 3
	// Премодерация (ADR 0076): каждая загрузка — работа для персонала, поэтому чаще 6 в час с пакетом 3 нельзя.
	avatarPremodRPS = 1.0 / 600
)

func isAvatarUpload(c *echo.Context) bool {
	return c.Request().Method == http.MethodPost && c.Request().URL.Path == "/account/profile/avatar"
}

func isOversizedUpload(c *echo.Context) bool {
	return isPosterUpload(c) || isAvatarUpload(c)
}

func avatarLimit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		if r.ContentLength > avatarBodyMax {
			return c.Redirect(http.StatusSeeOther, "/account?e=avatar_size")
		}
		r.Body = http.MaxBytesReader(c.Response(), r.Body, avatarBodyMax)
		return next(c)
	}
}

func profilesOn(vf view.Flags, d Deps) bool {
	return vf.PublicProfiles && d.Viewers != nil
}

func profileAPI(d Deps) viewerProfiles {
	if p, ok := d.Viewers.(viewerProfiles); ok {
		return p
	}
	return nil
}

func profileMod(d Deps) viewerProfileMod {
	if p, ok := d.AdminViewers.(viewerProfileMod); ok {
		return p
	}
	if p, ok := d.Viewers.(viewerProfileMod); ok {
		return p
	}
	return nil
}

type viewerProfiles interface {
	PublicByCode(ctx context.Context, code string) (viewer.PublicProfile, error)
	SessionProfile(ctx context.Context, tok string) (viewer.AccountProfile, error)
	SetProfilePublic(ctx context.Context, tok string, on bool) (viewer.AccountProfile, error)
	SetBio(ctx context.Context, tok, bio string) error
	SubmitAvatar(ctx context.Context, tok, key string, premod bool) (viewer.AvatarChange, error)
	RemoveAvatar(ctx context.Context, tok string) (viewer.AvatarChange, error)
	DismissAvatarNotice(ctx context.Context, tok string) error
	RotatePublicID(ctx context.Context, tok string) (string, error)
}

type viewerProfileMod interface {
	ListProfiles(ctx context.Context) ([]viewer.ProfileRow, error)
	ClearProfileField(ctx context.Context, a viewer.Actor, id int64, field string) (string, error)
}

func avatarURL(key string) string {
	if key == "" || !viewer.ValidPublicID(key) {
		return ""
	}
	return AvatarPrefix + key + avatar.Ext
}

func profileInitial(name string) string {
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return ""
}

func profileSince(c *echo.Context, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	m := lt(c, fmt.Sprintf("profile.month.%d", int(t.Month())))
	return lt(c, "profile.since", fmt.Sprintf("%s %d", m, t.Year()))
}

func registerAvatars(e *echo.Echo, store *poster.Store) {
	e.GET(AvatarPrefix+"*", func(c *echo.Context) error {
		req := c.Request()
		name := strings.TrimPrefix(req.URL.Path, AvatarPrefix)
		if store == nil || store.Root == nil || req.URL.RawPath != "" || !uploadedName.MatchString(name) || path.Ext(name) != avatar.Ext {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		f, err := store.Root.Open(name)
		if err != nil {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		h := c.Response().Header()
		h.Set("Content-Type", "image/webp")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "private, max-age=86400")
		h.Add("Vary", "Cookie")
		http.ServeContent(c.Response(), req, "", st.ModTime(), f)
		return nil
	})
}

// profileMuteMW — CSRF-токен для форм mute на /u/{код} (только при включённом user_mute).
func profileMuteMW(vf view.Flags, d Deps) []echo.MiddlewareFunc {
	if !userMuteOn(vf, d) {
		return nil
	}
	return []echo.MiddlewareFunc{profileCSRF(d.SecureCookies)}
}

func registerPublicProfiles(e *echo.Echo, vf view.Flags, d Deps) {
	if !vf.PublicProfiles {
		return
	}
	e.GET("/u/:code", func(c *echo.Context) error {
		h := c.Response().Header()
		h.Set("Cache-Control", "private, no-store")
		code := c.Param("code")
		api := profileAPI(d)
		if api == nil || !viewer.ValidPublicID(code) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		p, err := api.PublicByCode(ctx, code)
		if err != nil {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		name := p.Nickname
		if name == "" {
			name = lt(c, "profile.default_name")
		}
		pg := view.Page{Title: name, Flags: vf} // Indexable по умолчанию false
		m := view.PublicProfile{
			Name:      name,
			Initial:   profileInitial(p.Nickname),
			Bio:       p.Bio,
			AvatarURL: avatarURL(p.AvatarKey),
			Since:     profileSince(c, p.CreatedAt),
		}
		fillPublicFavorites(c, d, vf, p.PublicID, p.FavoritesPublic, &m)
		fillPublicWatchlist(c, d, vf, p.PublicID, p.WatchlistPublic, &m)
		fillProfileMute(c, d, vf, code, &m)
		return render(c, http.StatusOK, templates.PublicProfilePage(pg, m))
	}, profileMuteMW(vf, d)...)
}

func fillAccountProfile(c *echo.Context, d Deps, vf view.Flags, tok string, h *view.AccountHome) {
	if !vf.PublicProfiles {
		return
	}
	api := profileAPI(d)
	if api == nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
	defer cancel()
	p, err := api.SessionProfile(ctx, tok)
	if err != nil {
		return
	}
	h.ProfilePublic, h.PublicID, h.Bio, h.FavoritesPublic, h.WatchlistPublic = p.Public, p.PublicID, p.Bio, p.FavoritesPublic, p.WatchlistPublic
	h.AvatarURL = avatarURL(p.AvatarKey)
	h.AvatarPending, h.AvatarRejectReason, h.AvatarPremod = p.AvatarPending, p.AvatarRejectReason, vf.AvatarPremoderation
	if h.AvatarURL == "" {
		nick := h.Nickname
		if nick == "" {
			nick = p.Nickname
		}
		h.AvatarInitial = profileInitial(nick)
	}
}

func registerAccountProfile(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc, showHome func(*echo.Context, int, viewer.Session, view.AccountHome) error, withSession func(func(*echo.Context, viewer.Session) error) echo.HandlerFunc, setCookie func(*echo.Context, string, int)) {
	if !profilesOn(vf, d) {
		return
	}
	api := profileAPI(d)
	if api == nil {
		return
	}
	lim := ratelimit.New(profileRPS, profileBurst, profileKeys, nil)
	premod := vf.AvatarPremoderation
	upRPS := avatarRPS
	if premod {
		upRPS = avatarPremodRPS
	}
	upLim := ratelimit.New(upRPS, avatarBurst, profileKeys, nil)
	// limited — true, если запрос превысил лимит: ответ 429 уже отправлен, обработчик должен вернуть err как есть
	// (иначе после 429 выполнилось бы и само действие — лимит ничего не ограничивал бы).
	limited := func(c *echo.Context, s viewer.Session, l *ratelimit.Limiter) (bool, error) {
		if ok, wait := l.Allow(fmt.Sprintf("p:%d", s.UserID)); !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
			return true, showHome(c, http.StatusTooManyRequests, s, view.AccountHome{Error: lt(c, "notice.too_many")})
		}
		return false, nil
	}
	e.POST("/account/profile", withSession(func(c *echo.Context, s viewer.Session) error {
		if stop, err := limited(c, s, lim); stop {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := api.SetBio(ctx, viewerToken(c, d), c.FormValue("bio")); err != nil {
			if errors.Is(err, viewer.ErrBio) {
				h := view.AccountHome{Bio: c.FormValue("bio"), ProfilePublic: c.FormValue("public") == "1", ProfileError: lt(c, "error.bio_rules")}
				return showHome(c, http.StatusUnprocessableEntity, s, h)
			}
			if errors.Is(err, viewer.ErrNoSession) {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return err
		}
		if _, err := api.SetProfilePublic(ctx, viewerToken(c, d), c.FormValue("public") == "1"); err != nil {
			if errors.Is(err, viewer.ErrNoSession) {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=profile")
	}), mw...)
	e.POST("/account/profile/avatar", withSession(func(c *echo.Context, s viewer.Session) error {
		if stop, err := limited(c, s, upLim); stop {
			return err
		}
		if d.Avatars == nil {
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{ProfileError: lt(c, "error.avatar_format")})
		}
		fh, err := c.FormFile("avatar")
		if err != nil {
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{ProfileError: lt(c, "error.avatar_format")})
		}
		f, err := fh.Open()
		if err != nil {
			return err
		}
		defer f.Close()
		img, err := avatar.Process(f)
		switch {
		case errors.Is(err, avatar.ErrFormat):
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{ProfileError: lt(c, "error.avatar_format")})
		case errors.Is(err, avatar.ErrTooLarge):
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{ProfileError: lt(c, "error.avatar_size")})
		case errors.Is(err, avatar.ErrTooSmall):
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{ProfileError: lt(c, "error.avatar_small")})
		case errors.Is(err, avatar.ErrBusy):
			return showHome(c, http.StatusTooManyRequests, s, view.AccountHome{ProfileError: lt(c, "error.avatar_busy")})
		case err != nil:
			return err
		}
		// Премодерация: файл уходит в pending/, публично виден прежний одобренный аватар (ADR 0076).
		var key string
		if premod {
			key, err = d.Avatars.SavePending(img)
		} else {
			key, err = d.Avatars.Save(img)
		}
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		ch, err := api.SubmitAvatar(ctx, viewerToken(c, d), key, premod)
		if err != nil {
			if premod {
				_ = d.Avatars.RemovePending(key)
			} else {
				_ = d.Avatars.Remove(key)
			}
			if errors.Is(err, viewer.ErrNoSession) {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return err
		}
		removeAvatarFiles(d.Avatars, ch)
		if ch.Pending {
			return c.Redirect(http.StatusSeeOther, "/account?ok=avatar_pending")
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=avatar")
	}), append([]echo.MiddlewareFunc{avatarLimit}, mw...)...)
	e.POST("/account/profile/avatar/delete", withSession(func(c *echo.Context, s viewer.Session) error {
		if stop, err := limited(c, s, lim); stop {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		ch, err := api.RemoveAvatar(ctx, viewerToken(c, d))
		if errors.Is(err, viewer.ErrNoSession) {
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		if err != nil {
			return err
		}
		removeAvatarFiles(d.Avatars, ch)
		return c.Redirect(http.StatusSeeOther, "/account?ok=avatar_del")
	}), mw...)
	e.POST("/account/profile/avatar/dismiss", withSession(func(c *echo.Context, s viewer.Session) error {
		if stop, err := limited(c, s, lim); stop {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if err := api.DismissAvatarNotice(ctx, viewerToken(c, d)); err != nil {
			if errors.Is(err, viewer.ErrNoSession) {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account")
	}), mw...)
	e.POST("/account/profile/regenerate", withSession(func(c *echo.Context, s viewer.Session) error {
		if stop, err := limited(c, s, lim); stop {
			return err
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 10*time.Second)
		defer cancel()
		if _, err := api.RotatePublicID(ctx, viewerToken(c, d)); err != nil {
			if errors.Is(err, viewer.ErrNoSession) {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=profile_link")
	}), mw...)
}

// removeAvatarFiles удаляет файлы, вытесненные заменой или удалением аватара (одобренный и на проверке).
func removeAvatarFiles(st *poster.Store, ch viewer.AvatarChange) {
	if st == nil {
		return
	}
	if ch.OldApproved != "" {
		_ = st.Remove(ch.OldApproved)
	}
	if ch.OldPending != "" {
		_ = st.RemovePending(ch.OldPending)
	}
}

func registerAdminProfiles(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar,
	page func(string) view.Page,
) {
	if !k.vf.PublicProfiles {
		return
	}
	mod := profileMod(k.d)
	if mod == nil {
		return
	}
	actor := func(c *echo.Context, s auth.Session) viewer.Actor {
		a := k.actor(c, s)
		return viewer.Actor{ID: a.ID, Name: a.Name, IP: a.IP}
	}
	show := func(c *echo.Context, s auth.Session, code int, m view.AdminProfiles) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, err := mod.ListProfiles(ctx)
		if err != nil {
			return err
		}
		m.Bar = bar(c, s, "profiles")
		if m.Notice == "" {
			m.Notice = adminNotices[c.QueryParam("ok")]
		}
		if m.Error == "" {
			m.Error = adminErrors[c.QueryParam("e")]
		}
		for _, r := range rows {
			m.Items = append(m.Items, view.AdminProfile{
				ID: r.ID, PublicID: r.PublicID, Public: r.Public, Nickname: r.Nickname,
				HasBio: r.HasBio, HasAvatar: r.HasAvatar, Disabled: r.Disabled,
			})
		}
		return render(c, code, templates.AdminProfilesPage(page("Профили"), m))
	}
	e.GET("/admin/profiles", h(func(c *echo.Context, s auth.Session) error {
		return show(c, s, http.StatusOK, view.AdminProfiles{})
	}), k.mw...)
	clear := func(field string) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			vid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			old, err := mod.ClearProfileField(ctx, actor(c, s), vid, field)
			if errors.Is(err, viewer.ErrNotFound) {
				return redirect(c, "/admin/profiles", "e", "nochange")
			}
			if err != nil {
				return err
			}
			if field == "avatar" && old != "" && k.d.Avatars != nil {
				_ = k.d.Avatars.Remove(old)
			}
			return redirect(c, "/admin/profiles", "ok", "profile_cleared")
		})
	}
	e.POST("/admin/profiles/:id/name/clear", clear("name"), k.mw...)
	e.POST("/admin/profiles/:id/bio/clear", clear("bio"), k.mw...)
	e.POST("/admin/profiles/:id/avatar/clear", clear("avatar"), k.mw...)
}
