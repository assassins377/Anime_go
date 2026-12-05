package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/oauth"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// ViewerOAuth — вход через Google, Яндекс ID и VK ID (ADR 0090). Реализует viewer.Service.
type ViewerOAuth interface {
	OAuthStart(ctx context.Context, p oauth.Provider, purpose, sessionTok, next, inviteTok string) (viewer.OAuthBegin, error)
	OAuthConsume(ctx context.Context, p oauth.Provider, state, binding string) (viewer.OAuthState, error)
	OAuthFinish(ctx context.Context, st viewer.OAuthState, id oauth.Identity, sessionTok string, openReg bool) (viewer.OAuthOutcome, error)
	OAuthPendingInfo(ctx context.Context, tok string) (viewer.OAuthPending, error)
	OAuthSignup(ctx context.Context, tok, ip string) (string, string, error)
	OAuthIdentities(ctx context.Context, tok string) ([]viewer.OAuthLinked, bool, error)
	OAuthReauth(ctx context.Context, tok, password string) error
	OAuthUnlink(ctx context.Context, tok, password string, p oauth.Provider) error
}

const (
	oauthBindSecure    = "__Host-hp_oauth"
	oauthBindDev       = "hp_oauth"
	oauthPendingSecure = "__Host-hp_oauth_su"
	oauthPendingDev    = "hp_oauth_su"
	oauthCompletePath  = "/account/oauth/complete"
	oauthRPS           = 0.2 // старт и возврат: 1 запрос в 5 с на IP, запас 10
	oauthBurst         = 10
	oauthKeys          = 10000
)

func oauthOf(d Deps) ViewerOAuth {
	if d.ViewerOAuth != nil {
		return d.ViewerOAuth
	}
	if s, ok := d.Viewers.(ViewerOAuth); ok {
		return s
	}
	return nil
}

// oauthOn — флаг oauth_login, аккаунты зрителей и хотя бы один провайдер с ключами.
func oauthOn(vf view.Flags, d Deps) bool {
	return vf.OAuthLogin && d.Viewers != nil && d.Admin != nil && len(d.OAuth) > 0 && oauthOf(d) != nil
}

func oauthButtons(vf view.Flags, d Deps) []view.OAuthButton {
	if !oauthOn(vf, d) {
		return nil
	}
	var out []view.OAuthButton
	for _, p := range d.OAuth.Enabled() {
		out = append(out, view.OAuthButton{ID: string(p), Label: p.Label()})
	}
	return out
}

// oauthMessages — сообщения по коду из ?oauth= (allowlist; произвольный текст из URL не выводится).
var oauthMessages = map[string]struct {
	key    string
	notice bool
}{
	"cancel": {"oauth.err_cancel", false}, "state": {"oauth.err_state", false}, "failed": {"oauth.err_failed", false},
	"invite_only": {"oauth.err_invite_only", false}, "no_email": {"oauth.err_no_email", false},
	"email_exists": {"oauth.err_email_exists", false}, "taken": {"oauth.err_taken", false},
	"has_provider": {"oauth.err_has_provider", false}, "stale": {"oauth.err_stale", false},
	"linked": {"oauth.linked", true}, "unlinked": {"oauth.unlinked", true},
}

func oauthNotice(c *echo.Context, vf view.Flags, notice, errMsg *string) {
	if !vf.OAuthLogin {
		return
	}
	if m, ok := oauthMessages[c.QueryParam("oauth")]; ok {
		if m.notice {
			*notice = lt(c, m.key)
		} else {
			*errMsg = lt(c, m.key)
		}
	}
}

// fillOAuth — раздел «Вход через сервисы» и признак аккаунта без пароля.
func fillOAuth(c *echo.Context, vf view.Flags, d Deps, tok string, h *view.AccountHome) {
	svc := oauthOf(d)
	if svc == nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	list, pwSet, err := svc.OAuthIdentities(ctx, tok)
	if err != nil {
		return
	}
	h.NoPassword = !pwSet
	if !oauthOn(vf, d) {
		return
	}
	h.OAuthOn = true
	linked := map[oauth.Provider]bool{}
	for _, l := range list {
		linked[l.Provider] = true
		h.OAuthLinked = append(h.OAuthLinked, view.OAuthLinked{ID: string(l.Provider), Label: l.Provider.Label(), Email: l.Email, Since: fmtTime(l.Since)})
	}
	for _, p := range d.OAuth.Enabled() {
		if !linked[p] {
			h.OAuthAvailable = append(h.OAuthAvailable, view.OAuthButton{ID: string(p), Label: p.Label()})
		}
	}
}

// noPassword — у вошедшего зрителя нет пароля (ADR 0090); ошибка — как «пароль есть».
func noPassword(c *echo.Context, d Deps, tok string) bool {
	svc := oauthOf(d)
	if svc == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	_, pwSet, err := svc.OAuthIdentities(ctx, tok)
	return err == nil && !pwSet
}

// registerOAuth — /account/oauth/… (ADR 0090): только при флаге и только для провайдеров с ключами.
func registerOAuth(e *echo.Echo, vf view.Flags, d Deps, mw []echo.MiddlewareFunc,
	showHome func(*echo.Context, int, viewer.Session, view.AccountHome) error) {
	if !oauthOn(vf, d) {
		return
	}
	svc := oauthOf(d)
	secure := d.SecureCookies
	lim := ratelimit.New(oauthRPS, oauthBurst, oauthKeys, nil)
	sessName, bindName, pendName, linkName := viewerCookieName(secure), oauthBindDev, oauthPendingDev, viewerLinkDev
	if secure {
		bindName, pendName, linkName = oauthBindSecure, oauthPendingSecure, viewerLinkSecure
	}
	setC := func(c *echo.Context, name, val string, maxAge int) {
		c.SetCookie(&http.Cookie{Name: name, Value: val, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	get := func(c *echo.Context, name string) string {
		if ck, err := c.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	ip := func(c *echo.Context) string { return ipKey(c.Request(), d.TrustLoopbackProxy) }
	allow := func(c *echo.Context) bool {
		ok, wait := lim.Allow("oauth:" + ip(c))
		if !ok {
			c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
		}
		return ok
	}
	invite := func(c *echo.Context) string {
		v := get(c, linkName)
		if len(v) > 2 && v[:2] == "i." {
			return v[2:]
		}
		return ""
	}
	ctxOf := func(c *echo.Context) (context.Context, context.CancelFunc) {
		return context.WithTimeout(viewer.WithDevice(c.Request().Context(), c.Request().UserAgent()), 15*time.Second)
	}
	toLogin := func(c *echo.Context, code string) error {
		return c.Redirect(http.StatusSeeOther, "/account/login?oauth="+code)
	}
	toAccount := func(c *echo.Context, code string) error {
		return c.Redirect(http.StatusSeeOther, "/account?oauth="+code)
	}
	reauthErr := func(c *echo.Context, s viewer.Session, err error) error {
		switch {
		case errors.Is(err, viewer.ErrNoSession):
			return c.Redirect(http.StatusSeeOther, "/account/login")
		case errors.Is(err, viewer.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			return showHome(c, http.StatusTooManyRequests, s, view.AccountHome{Error: lt(c, "notice.too_many")})
		case errors.Is(err, viewer.ErrInvalid):
			return showHome(c, http.StatusUnauthorized, s, view.AccountHome{Error: lt(c, "error.current_password")})
		case errors.Is(err, viewer.ErrReauthStale):
			return showHome(c, http.StatusForbidden, s, view.AccountHome{Error: lt(c, "oauth.err_stale")})
		case errors.Is(err, viewer.ErrOAuthLastMethod):
			return showHome(c, http.StatusConflict, s, view.AccountHome{Error: lt(c, "oauth.err_last")})
		}
		return err
	}
	begin := func(c *echo.Context, cl oauth.Client, purpose, sessTok, next string) error {
		ctx, cancel := ctxOf(c)
		defer cancel()
		b, err := svc.OAuthStart(ctx, cl.Provider(), purpose, sessTok, next, invite(c))
		if err != nil {
			return err
		}
		u, err := cl.AuthURL(ctx, b.State, oauth.Challenge(b.Verifier), b.Nonce)
		if err != nil {
			slog.Warn("oauth auth url", "provider", cl.Provider(), "err", err)
			if purpose == viewer.PurposeLink {
				return toAccount(c, "failed")
			}
			return toLogin(c, "failed")
		}
		setC(c, bindName, b.Binding, int(viewer.OAuthStateTTL.Seconds()))
		return c.Redirect(http.StatusSeeOther, u)
	}

	for _, p := range d.OAuth.Enabled() {
		cl := d.OAuth[p]
		base := "/account/oauth/" + string(p)
		e.POST(base+"/start", func(c *echo.Context) error {
			if !allow(c) {
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
			next := SafeNext(c.FormValue("next"))
			if next == "/" {
				next = ""
			}
			return begin(c, cl, viewer.PurposeLogin, "", next)
		}, mw...)
		e.POST(base+"/link", func(c *echo.Context) error {
			s, ok := viewerSession(c, d)
			if !ok {
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			if !allow(c) {
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
			ctx, cancel := ctxOf(c)
			err := svc.OAuthReauth(ctx, get(c, sessName), c.FormValue("password"))
			cancel()
			if err != nil {
				return reauthErr(c, s, err)
			}
			return begin(c, cl, viewer.PurposeLink, get(c, sessName), "")
		}, mw...)
		e.POST(base+"/unlink", func(c *echo.Context) error {
			s, ok := viewerSession(c, d)
			if !ok {
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			ctx, cancel := ctxOf(c)
			defer cancel()
			err := svc.OAuthUnlink(ctx, get(c, sessName), c.FormValue("password"), p)
			if errors.Is(err, viewer.ErrNotFound) {
				return toAccount(c, "unlinked")
			}
			if err != nil {
				return reauthErr(c, s, err)
			}
			slog.Info("viewer oauth unlink", "provider", p)
			return toAccount(c, "unlinked")
		}, mw...)
		// Возврат провайдера: межсайтовый GET (CSRF-cookie Strict сюда не приходит) — защита state,
		// привязанным к cookie браузера (Lax), PKCE и nonce. Код в URL одноразовый; страница только редиректит.
		e.GET(oauth.CallbackPath(p), func(c *echo.Context) error {
			c.Response().Header().Set("Referrer-Policy", "no-referrer")
			if !allow(c) {
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
			binding := get(c, bindName)
			setC(c, bindName, "", -1)
			q := c.QueryParams()
			state, code := q.Get("state"), q.Get("code")
			ctx, cancel := ctxOf(c)
			defer cancel()
			st, err := svc.OAuthConsume(ctx, p, state, binding)
			if err != nil {
				slog.Warn("oauth state rejected", "provider", p, "ip", ip(c))
				if q.Get("error") != "" {
					return toLogin(c, "cancel")
				}
				return toLogin(c, "state")
			}
			fail := func(code string) error {
				if st.Purpose == viewer.PurposeLink {
					return toAccount(c, code)
				}
				return toLogin(c, code)
			}
			if q.Get("error") != "" {
				return fail("cancel")
			}
			if code == "" || len(code) > 2048 || !cl.CheckIssuer(q.Get("iss")) {
				slog.Warn("oauth callback rejected", "provider", p, "ip", ip(c))
				return fail("state")
			}
			id, err := cl.Exchange(ctx, oauth.Callback{Code: code, State: state, DeviceID: q.Get("device_id"), Iss: q.Get("iss"), Verifier: st.Verifier, Nonce: st.Nonce})
			if err != nil {
				slog.Warn("oauth exchange failed", "provider", p, "err", err)
				return fail("failed")
			}
			out, err := svc.OAuthFinish(ctx, st, id, get(c, sessName), vf.OpenRegistration)
			var banned viewer.LoginBanned
			switch {
			case errors.As(err, &banned):
				until := lt(c, "sanction.indefinite")
				if !banned.Until.IsZero() {
					until = banned.Until.UTC().Format("02.01.2006 15:04 UTC")
				}
				f := view.AccountForm{Error: lt(c, "error.login_banned", banned.Reason, until), OpenReg: vf.OpenRegistration, CSRF: viewerCSRFToken(c)}
				return render(c, http.StatusForbidden, templates.AccountLogin(view.Page{Title: lt(c, "page.login"), Flags: vf}, f))
			case errors.Is(err, viewer.ErrInvalid):
				return fail("failed")
			case errors.Is(err, viewer.ErrOAuthState), errors.Is(err, viewer.ErrNoSession):
				return fail("state")
			case errors.Is(err, viewer.ErrOAuthInviteOnly):
				return fail("invite_only")
			case errors.Is(err, viewer.ErrOAuthNoEmail):
				return fail("no_email")
			case errors.Is(err, viewer.ErrOAuthEmailExists):
				return fail("email_exists")
			case errors.Is(err, viewer.ErrOAuthTaken):
				return fail("taken")
			case errors.Is(err, viewer.ErrOAuthHasProvider):
				return fail("has_provider")
			case err != nil:
				return err
			}
			switch out.Kind {
			case "login":
				if old := get(c, sessName); old != "" {
					if v, ok := d.Viewers.(interface {
						Logout(context.Context, string) error
					}); ok {
						_ = v.Logout(ctx, old)
					}
				}
				setC(c, sessName, out.Session, 0)
				slog.Info("viewer oauth login", "provider", p, "ip", ip(c))
				if out.Next != "" {
					return c.Redirect(http.StatusSeeOther, SafeNext(out.Next))
				}
				return c.Redirect(http.StatusSeeOther, "/")
			case "signup":
				setC(c, pendName, out.Pending, int(viewer.OAuthPendingTTL.Seconds()))
				return c.Redirect(http.StatusSeeOther, oauthCompletePath)
			default:
				slog.Info("viewer oauth link", "provider", p)
				return toAccount(c, "linked")
			}
		}, noStore)
	}

	showComplete := func(c *echo.Context, code int, m view.OAuthComplete) error {
		m.CSRF = viewerCSRFToken(c)
		return render(c, code, templates.AccountOAuthComplete(view.Page{Title: lt(c, "oauth.complete_h1"), Flags: vf}, m))
	}
	pending := func(c *echo.Context) (view.OAuthComplete, bool, error) {
		ctx, cancel := ctxOf(c)
		defer cancel()
		pi, err := svc.OAuthPendingInfo(ctx, get(c, pendName))
		if errors.Is(err, viewer.ErrToken) {
			return view.OAuthComplete{Invalid: true}, false, nil
		}
		if err != nil {
			return view.OAuthComplete{}, false, err
		}
		return view.OAuthComplete{Provider: pi.Provider.Label(), Email: pi.Email, Verified: pi.Verified}, true, nil
	}
	e.GET(oauthCompletePath, func(c *echo.Context) error {
		m, ok, err := pending(c)
		if err != nil {
			return err
		}
		if !ok {
			return showComplete(c, http.StatusNotFound, m)
		}
		return showComplete(c, http.StatusOK, m)
	}, mw...)
	e.POST(oauthCompletePath, func(c *echo.Context) error {
		m, ok, err := pending(c)
		if err != nil {
			return err
		}
		if !ok {
			return showComplete(c, http.StatusNotFound, m)
		}
		if c.FormValue("adult") != "1" {
			m.Error = lt(c, "error.age_accept")
			return showComplete(c, http.StatusUnprocessableEntity, m)
		}
		ctx, cancel := ctxOf(c)
		defer cancel()
		stok, next, err := svc.OAuthSignup(ctx, get(c, pendName), ip(c))
		switch {
		case errors.Is(err, viewer.ErrThrottled):
			c.Response().Header().Set("Retry-After", "900")
			m.Error = lt(c, "notice.too_many")
			return showComplete(c, http.StatusTooManyRequests, m)
		case errors.Is(err, viewer.ErrToken):
			setC(c, pendName, "", -1)
			return showComplete(c, http.StatusNotFound, view.OAuthComplete{Invalid: true})
		case errors.Is(err, viewer.ErrOAuthEmailExists):
			setC(c, pendName, "", -1)
			return toLogin(c, "email_exists")
		case errors.Is(err, viewer.ErrOAuthTaken):
			setC(c, pendName, "", -1)
			return toLogin(c, "taken")
		case err != nil:
			return err
		}
		setC(c, pendName, "", -1)
		setC(c, linkName, "", -1)
		if old := get(c, sessName); old != "" {
			if v, ok := d.Viewers.(interface {
				Logout(context.Context, string) error
			}); ok {
				_ = v.Logout(ctx, old)
			}
		}
		setC(c, sessName, stok, 0)
		slog.Info("viewer oauth signup", "ip", ip(c))
		if next != "" {
			return c.Redirect(http.StatusSeeOther, SafeNext(next))
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=welcome")
	}, mw...)
}
