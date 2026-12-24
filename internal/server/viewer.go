package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/viewer"
	"goanime/web/templates"
	"goanime/web/view"
)

// ViewerAuth — аккаунты зрителей (реализует viewer.Service; ADR 0014). nil в Deps — маршрутов
// /account нет. Маршруты регистрируются только вместе с админкой (закрытый staging, APP_ADMIN).
type ViewerAuth interface {
	Login(ctx context.Context, email, password, ip string) (string, error)
	Session(ctx context.Context, tok string) (viewer.Session, error)
	Logout(ctx context.Context, tok string) error
	InviteEmail(ctx context.Context, tok string) (string, error)
	Register(ctx context.Context, tok, password, ip string) (string, error)
	RegisterOpen(ctx context.Context, email, password, ip string) (string, error)
	RequestReset(ctx context.Context, email, ip string) error
	CheckReset(ctx context.Context, tok string) error
	ResetPassword(ctx context.Context, tok, password, ip string) error
	ChangePassword(ctx context.Context, tok, current, next string) (string, error)
	ConfirmEmail(ctx context.Context, tok string) (string, error)
	CheckConfirm(ctx context.Context, tok string) error
	RequestConfirm(ctx context.Context, email, ip string) error
	RequestConfirmSession(ctx context.Context, tok string) error
	// L3, этап 1 (ADR 0016): никнейм и свои сессии; владелец — только из токена сессии.
	SetNickname(ctx context.Context, tok, nickname string) (string, error)
	Sessions(ctx context.Context, tok string) ([]viewer.SessionInfo, error)
	RevokeSession(ctx context.Context, tok string, id int64) (bool, error)
	RevokeOtherSessions(ctx context.Context, tok string) (int64, error)
	LogoutAll(ctx context.Context, tok string) (int64, error)
	SetWatchPrefs(ctx context.Context, tok string, remember, show bool) error
}

// AdminViewers — приглашения и управление зрителями из админки.
type AdminViewers interface {
	CreateInvite(ctx context.Context, a viewer.Actor, email string) (viewer.Invite, error)
	RevokeInvite(ctx context.Context, a viewer.Actor, id int64) error
	Invites(ctx context.Context) ([]db.ListViewerInvitesRow, error)
	Viewers(ctx context.Context) ([]db.ListViewersRow, error)
	SetDisabled(ctx context.Context, a viewer.Actor, id int64, disabled bool) error
	RevokeSessions(ctx context.Context, a viewer.Actor, id int64) (int64, error)
}

const (
	viewerCookieSecure = "__Host-hp_viewer"
	viewerCookieDev    = "hp_viewer"
	// Одноразовая ссылка (приглашение/сброс) переносится из URL в cookie и сразу убирается из адреса.
	viewerLinkSecure = "__Host-hp_vlink"
	viewerLinkDev    = "hp_vlink"
	viewerCSRFCookie = "_csrf_viewer"
	viewerFailMsg    = "Неверная электронная почта или пароль."
	passwordLenMsg   = "Пароль должен быть не короче 12 символов."
)

func viewerCookieName(secure bool) string {
	if secure {
		return viewerCookieSecure
	}
	return viewerCookieDev
}

// viewerCSRF — токен формы для маршрутов /account (cookie Path=/account).
// skipper nil — проверять каждый запрос (POST). На GET / пропускаем гостя,
// чтобы публичный кэш главной не получал Set-Cookie (ADR 0030).
func viewerCSRF(secure bool, skipper middleware.Skipper) echo.MiddlewareFunc {
	return middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     viewerCSRFCookie,
		CookiePath:     "/account",
		CookieHTTPOnly: true,
		CookieSecure:   secure,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		Skipper:        skipper,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
}

func viewerCSRFToken(c *echo.Context) string {
	t, _ := c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
	return t
}

// viewerSession — сессия зрителя из cookie; ошибка БД — как отсутствие сессии (fail closed).
func viewerSession(c *echo.Context, d Deps) (viewer.Session, bool) {
	if d.Viewers == nil {
		return viewer.Session{}, false
	}
	ck, err := c.Cookie(viewerCookieName(d.SecureCookies))
	if err != nil || ck.Value == "" {
		return viewer.Session{}, false
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	s, err := d.Viewers.Session(ctx, ck.Value)
	if err != nil && !errors.Is(err, viewer.ErrNoSession) {
		slog.Error("viewer session", "err", err)
	}
	return s, err == nil
}

func registerViewer(e *echo.Echo, vf view.Flags, d Deps) {
	v := d.Viewers
	if v == nil || d.Admin == nil {
		return
	}
	secure := d.SecureCookies
	name := viewerCookieName(secure)
	linkName := viewerLinkDev
	if secure {
		linkName = viewerLinkSecure
	}
	csrf := viewerCSRF(secure, nil)
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), csrf}
	setCookie := func(c *echo.Context, val string, maxAge int) {
		c.SetCookie(&http.Cookie{Name: name, Value: val, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	token := func(c *echo.Context) string {
		if ck, err := c.Cookie(name); err == nil {
			return ck.Value
		}
		return ""
	}
	// link: kind i — приглашение, r — сброс, c — подтверждение email. Cookie на час.
	setLink := func(c *echo.Context, kind, tok string, maxAge int) {
		val := ""
		if tok != "" {
			val = kind + "." + tok
		}
		c.SetCookie(&http.Cookie{Name: linkName, Value: val, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: secure, SameSite: http.SameSiteLaxMode})
	}
	link := func(c *echo.Context, kind string) string {
		ck, err := c.Cookie(linkName)
		if err != nil || len(ck.Value) < 3 || ck.Value[:2] != kind+"." {
			return ""
		}
		return ck.Value[2:]
	}
	csrfTok := viewerCSRFToken
	timeout := func(c *echo.Context) (context.Context, context.CancelFunc) {
		// Метка устройства для новой сессии (вход, регистрация, смена пароля); полный UA не хранится.
		return context.WithTimeout(viewer.WithDevice(c.Request().Context(), c.Request().UserAgent()), 10*time.Second)
	}
	ip := func(c *echo.Context) string { return ipKey(c.Request(), d.TrustLoopbackProxy) }
	page := func(title string) view.Page { return view.Page{Title: title, Flags: vf} }
	throttled := func(c *echo.Context) {
		c.Response().Header().Set("Retry-After", "900")
	}
	nextOf := func(c *echo.Context) string {
		n := c.FormValue("next")
		if n == "" {
			n = c.QueryParam("next")
		}
		if n == "" {
			return ""
		}
		if s := SafeNext(n); s != "/" {
			return s
		}
		return ""
	}

	showLogin := func(c *echo.Context, code int, f view.AccountForm) error {
		f.CSRF = csrfTok(c)
		f.OpenReg = vf.OpenRegistration
		f.OAuth = oauthButtons(vf, d)
		return render(c, code, templates.AccountLogin(page(lt(c, "page.login")), f))
	}
	e.GET("/account/login", func(c *echo.Context) error {
		if _, ok := viewerSession(c, d); ok {
			return c.Redirect(http.StatusSeeOther, "/account")
		}
		f := view.AccountForm{Next: nextOf(c), OpenReg: vf.OpenRegistration}
		switch c.QueryParam("ok") {
		case "reset":
			f.Notice = lt(c, "notice.password_changed_login")
		case "out":
			f.Notice = lt(c, "notice.logged_out")
		case "outall":
			f.Notice = lt(c, "notice.logged_out_all")
		case "checkmail":
			f.Notice = lt(c, "notice.confirm_mail_sent")
		}
		oauthNotice(c, vf, &f.Notice, &f.Error)
		return showLogin(c, http.StatusOK, f)
	}, mw...)
	e.POST("/account/login", func(c *echo.Context) error {
		email, pass := c.FormValue("email"), c.FormValue("password")
		if len(email) > 254 {
			email = email[:254]
		}
		ctx, cancel := timeout(c)
		defer cancel()
		tok, err := v.Login(ctx, email, pass, ip(c))
		f := view.AccountForm{Email: email, Next: nextOf(c)}
		switch {
		case errors.Is(err, viewer.ErrThrottled):
			slog.Warn("viewer login throttled", "ip", ip(c))
			throttled(c)
			f.Error = lt(c, "notice.too_many")
			return showLogin(c, http.StatusTooManyRequests, f)
		case errors.Is(err, viewer.ErrInvalid):
			slog.Warn("viewer login failed", "ip", ip(c))
			f.Error = lt(c, "error.bad_login")
			return showLogin(c, http.StatusUnauthorized, f)
		}
		var banned viewer.LoginBanned
		if errors.As(err, &banned) {
			until := lt(c, "sanction.indefinite")
			if !banned.Until.IsZero() {
				until = banned.Until.UTC().Format("02.01.2006 15:04 UTC")
			}
			f.Error = lt(c, "error.login_banned", banned.Reason, until)
			return showLogin(c, http.StatusForbidden, f)
		}
		if err != nil {
			return err
		}
		if old := token(c); old != "" {
			_ = v.Logout(ctx, old)
		}
		setCookie(c, tok, 0)
		slog.Info("viewer login ok", "ip", ip(c))
		if n := nextOf(c); n != "" {
			return c.Redirect(http.StatusSeeOther, n)
		}
		return c.Redirect(http.StatusSeeOther, "/")
	}, mw...)
	e.POST("/account/logout", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if err := v.Logout(ctx, token(c)); err != nil {
			return err
		}
		setCookie(c, "", -1)
		return c.Redirect(http.StatusSeeOther, "/account/login?ok=out")
	}, mw...)

	// Ссылки из писем: токен переносится в cookie, адрес без токена (не попадает в историю и Referer).
	linkHandler := func(kind, to string) echo.HandlerFunc {
		return func(c *echo.Context) error {
			t := c.QueryParam("t")
			if len(t) != 43 {
				t = ""
			}
			setLink(c, kind, t, 3600)
			return c.Redirect(http.StatusSeeOther, to)
		}
	}
	e.GET(viewer.InvitePath, linkHandler("i", "/account/register"), noStore)
	e.GET(viewer.ResetPath, linkHandler("r", "/account/password/reset"), noStore)
	e.GET(viewer.ConfirmPath, linkHandler("c", "/account/email/confirm"), noStore)

	showRegister := func(c *echo.Context, code int, f view.AccountForm) error {
		f.CSRF = csrfTok(c)
		f.OAuth = oauthButtons(vf, d)
		return render(c, code, templates.AccountRegister(page(lt(c, "page.register")), f))
	}
	e.GET("/account/register", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		email, err := v.InviteEmail(ctx, link(c, "i"))
		switch {
		case err == nil:
			return showRegister(c, http.StatusOK, view.AccountForm{Email: email})
		case errors.Is(err, viewer.ErrToken) && vf.OpenRegistration:
			return showRegister(c, http.StatusOK, view.AccountForm{Open: true})
		case errors.Is(err, viewer.ErrToken):
			return showRegister(c, http.StatusNotFound, view.AccountForm{Invalid: true})
		default:
			return err
		}
	}, mw...)
	e.POST("/account/register", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		tok := link(c, "i")
		email, err := v.InviteEmail(ctx, tok)
		inviteOK := err == nil
		if errors.Is(err, viewer.ErrToken) && !vf.OpenRegistration {
			return showRegister(c, http.StatusNotFound, view.AccountForm{Invalid: true})
		}
		if err != nil && !errors.Is(err, viewer.ErrToken) {
			return err
		}
		if inviteOK {
			f := view.AccountForm{Email: email}
			if c.FormValue("adult") != "1" {
				f.Error = lt(c, "error.age_accept")
				return showRegister(c, http.StatusUnprocessableEntity, f)
			}
			stok, err := v.Register(ctx, tok, c.FormValue("password"), ip(c))
			switch {
			case errors.Is(err, viewer.ErrThrottled):
				throttled(c)
				f.Error = lt(c, "notice.too_many")
				return showRegister(c, http.StatusTooManyRequests, f)
			case errors.Is(err, viewer.ErrPassword):
				f.Error = lt(c, "error.password_len")
				return showRegister(c, http.StatusUnprocessableEntity, f)
			case errors.Is(err, viewer.ErrToken):
				return showRegister(c, http.StatusNotFound, view.AccountForm{Invalid: true})
			case err != nil:
				return err
			}
			setLink(c, "", "", -1)
			if old := token(c); old != "" {
				_ = v.Logout(ctx, old)
			}
			setCookie(c, stok, 0)
			slog.Info("viewer registered", "ip", ip(c))
			return c.Redirect(http.StatusSeeOther, "/account?ok=welcome")
		}
		// Открытая регистрация (флаг open_registration).
		f := view.AccountForm{Open: true, Email: c.FormValue("email")}
		if len(f.Email) > 254 {
			f.Email = f.Email[:254]
		}
		if c.FormValue("adult") != "1" {
			f.Error = lt(c, "error.age_accept")
			return showRegister(c, http.StatusUnprocessableEntity, f)
		}
		stok, err := v.RegisterOpen(ctx, f.Email, c.FormValue("password"), ip(c))
		switch {
		case errors.Is(err, viewer.ErrThrottled):
			throttled(c)
			f.Error = lt(c, "notice.too_many")
			return showRegister(c, http.StatusTooManyRequests, f)
		case errors.Is(err, viewer.ErrPassword):
			f.Error = lt(c, "error.password_len")
			return showRegister(c, http.StatusUnprocessableEntity, f)
		case errors.Is(err, viewer.ErrEmail):
			f.Error = lt(c, "error.bad_email")
			return showRegister(c, http.StatusUnprocessableEntity, f)
		case errors.Is(err, viewer.ErrMail):
			f.Error = lt(c, "error.register_unavailable")
			return showRegister(c, http.StatusServiceUnavailable, f)
		case err != nil:
			return err
		}
		if old := token(c); old != "" {
			_ = v.Logout(ctx, old)
		}
		// Сессию не ставим ни в одном исходе (ADR 0018): иначе занятый подтверждённый адрес
		// отличался бы другим Location и отсутствием cookie. stok зарезервирован интерфейсом и всегда пуст.
		_ = stok
		slog.Info("viewer open registered", "ip", ip(c))
		return c.Redirect(http.StatusSeeOther, "/account/login?ok=checkmail")
	}, mw...)

	// Подтверждение email (ADR 0018). GET ничего не меняет — только показывает кнопку: подтверждение
	// и вход выполняет POST с CSRF-токеном. Иначе чужой сайт переходом по ссылке злоумышленника
	// вошёл бы за посетителя в чужой аккаунт (login CSRF), а предпросмотр ссылки погасил бы её.
	e.GET("/account/email/confirm", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if err := v.CheckConfirm(ctx, link(c, "c")); errors.Is(err, viewer.ErrToken) {
			setLink(c, "", "", -1)
			return render(c, http.StatusNotFound, templates.AccountConfirm(page(lt(c, "page.confirm")), view.AccountForm{Invalid: true}))
		} else if err != nil {
			return err
		}
		return render(c, http.StatusOK, templates.AccountConfirm(page(lt(c, "page.confirm")), view.AccountForm{CSRF: csrfTok(c)}))
	}, mw...)
	e.POST("/account/email/confirm", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		tok := link(c, "c")
		stok, err := v.ConfirmEmail(ctx, tok)
		setLink(c, "", "", -1)
		if errors.Is(err, viewer.ErrToken) {
			return render(c, http.StatusNotFound, templates.AccountConfirm(page(lt(c, "page.confirm")), view.AccountForm{Invalid: true}))
		}
		if err != nil {
			return err
		}
		if old := token(c); old != "" {
			_ = v.Logout(ctx, old)
		}
		setCookie(c, stok, 0)
		return c.Redirect(http.StatusSeeOther, "/account?ok=confirmed")
	}, mw...)
	showResend := func(c *echo.Context, code int, f view.AccountForm) error {
		f.CSRF = csrfTok(c)
		return render(c, code, templates.AccountConfirmResend(page(lt(c, "page.confirm")), f))
	}
	e.GET("/account/confirm/resend", func(c *echo.Context) error {
		f := view.AccountForm{}
		if c.QueryParam("ok") == "sent" {
			f.Notice = lt(c, "notice.reset_mail_sent")
		}
		return showResend(c, http.StatusOK, f)
	}, mw...)
	e.POST("/account/confirm/resend", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		// Вошедший неподтверждённый — resend по сессии (без поля email).
		if s, ok := viewerSession(c, d); ok && !s.Confirmed {
			err := v.RequestConfirmSession(ctx, token(c))
			if errors.Is(err, viewer.ErrThrottled) {
				throttled(c)
				return c.Redirect(http.StatusSeeOther, "/account?e=throttle")
			}
			if err != nil && !errors.Is(err, viewer.ErrNoSession) {
				return err
			}
			return c.Redirect(http.StatusSeeOther, "/account?ok=resent")
		}
		err := v.RequestConfirm(ctx, c.FormValue("email"), ip(c))
		if errors.Is(err, viewer.ErrThrottled) {
			throttled(c)
			return showResend(c, http.StatusTooManyRequests, view.AccountForm{Error: lt(c, "notice.too_many")})
		}
		if err != nil {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account/confirm/resend?ok=sent")
	}, mw...)

	showForgot := func(c *echo.Context, code int, f view.AccountForm) error {
		f.CSRF = csrfTok(c)
		return render(c, code, templates.AccountForgot(page(lt(c, "page.forgot")), f))
	}
	e.GET("/account/password/forgot", func(c *echo.Context) error {
		return showForgot(c, http.StatusOK, view.AccountForm{})
	}, mw...)
	e.POST("/account/password/forgot", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		err := v.RequestReset(ctx, c.FormValue("email"), ip(c))
		if errors.Is(err, viewer.ErrThrottled) {
			throttled(c)
			return showForgot(c, http.StatusTooManyRequests, view.AccountForm{Error: lt(c, "error.too_many_requests")})
		}
		if err != nil {
			return err
		}
		// Один ответ для любого адреса: наличие аккаунта не раскрывается.
		return showForgot(c, http.StatusOK, view.AccountForm{Notice: lt(c, "notice.forgot_sent")})
	}, mw...)

	showReset := func(c *echo.Context, code int, f view.AccountForm) error {
		f.CSRF = csrfTok(c)
		return render(c, code, templates.AccountReset(page(lt(c, "page.reset")), f))
	}
	e.GET("/account/password/reset", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if err := v.CheckReset(ctx, link(c, "r")); errors.Is(err, viewer.ErrToken) {
			return showReset(c, http.StatusNotFound, view.AccountForm{Invalid: true})
		} else if err != nil {
			return err
		}
		return showReset(c, http.StatusOK, view.AccountForm{})
	}, mw...)
	e.POST("/account/password/reset", func(c *echo.Context) error {
		ctx, cancel := timeout(c)
		defer cancel()
		err := v.ResetPassword(ctx, link(c, "r"), c.FormValue("password"), ip(c))
		switch {
		case errors.Is(err, viewer.ErrThrottled):
			throttled(c)
			return showReset(c, http.StatusTooManyRequests, view.AccountForm{Error: lt(c, "notice.too_many")})
		case errors.Is(err, viewer.ErrPassword):
			return showReset(c, http.StatusUnprocessableEntity, view.AccountForm{Error: lt(c, "error.password_len")})
		case errors.Is(err, viewer.ErrToken):
			return showReset(c, http.StatusNotFound, view.AccountForm{Invalid: true})
		case err != nil:
			return err
		}
		setLink(c, "", "", -1)
		setCookie(c, "", -1)
		slog.Info("viewer password reset", "ip", ip(c))
		return c.Redirect(http.StatusSeeOther, "/account/login?ok=reset")
	}, mw...)

	showHome := func(c *echo.Context, code int, s viewer.Session, h view.AccountHome) error {
		h.CSRF, h.Email, h.Nickname, h.Confirmed = csrfTok(c), s.Email, s.Nickname, s.Confirmed
		h.RememberProgress, h.ShowContinue = s.RememberProgress, s.ShowContinue
		if h.NickInput == "" && code == http.StatusOK {
			h.NickInput = s.Nickname
		}
		ctx, cancel := timeout(c)
		defer cancel()
		list, err := v.Sessions(ctx, token(c))
		if err != nil && !errors.Is(err, viewer.ErrNoSession) {
			return err
		}
		for _, r := range list {
			dev := r.Device
			if dev == "" {
				dev = lt(c, "account.unknown_device")
			}
			h.Sessions = append(h.Sessions, view.AccountSession{ID: r.ID, Device: dev, Created: fmtTime(r.Created), LastSeen: fmtTime(r.LastSeen), Current: r.Current})
		}
		if d.Moderation != nil {
			if notices, nerr := d.Moderation.Active(ctx, s.UserID); nerr != nil {
				return nerr
			} else {
				h.Sanctions = notices
			}
		}
		if err := fillAccountFollows(c, d, vf, s.UserID, &h); err != nil {
			return err
		}
		fillAccountNotifications(c, d, vf, s.UserID, &h)
		fillAccountProfile(c, d, vf, token(c), &h)
		fillOAuth(c, vf, d, token(c), &h)
		pg := page(lt(c, "page.account"))
		pg.Viewer = displayName(c, s)
		return render(c, code, templates.AccountHomePage(pg, h))
	}
	e.GET("/account", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		h := view.AccountHome{}
		switch c.QueryParam("ok") {
		case "welcome":
			h.Notice = lt(c, "notice.created_ok")
		case "checkmail":
			h.Notice = lt(c, "notice.created_confirm")
		case "confirmed":
			h.Notice = lt(c, "notice.confirmed")
		case "resent":
			h.Notice = lt(c, "notice.confirm_resent")
		case "password":
			h.Notice = lt(c, "notice.password_changed")
		case "nick":
			h.Notice = lt(c, "notice.nick_saved")
		case "prefs":
			h.Notice = lt(c, "notice.prefs_saved")
		case "session":
			h.Notice = lt(c, "notice.session_ended")
		case "others":
			h.Notice = lt(c, "notice.other_sessions_ended")
		case "appeal":
			h.Notice = lt(c, "notice.appeal_sent")
		case "profile":
			h.Notice = lt(c, "notice.profile_saved")
		case "avatar":
			h.Notice = lt(c, "notice.avatar_saved")
		case "avatar_pending":
			h.Notice = lt(c, "notice.avatar_pending")
		case "avatar_del":
			h.Notice = lt(c, "notice.avatar_removed")
		case "profile_link":
			h.Notice = lt(c, "notice.profile_link_changed")
		case "fav_privacy":
			h.Notice = lt(c, "account.favorites_privacy_saved")
		case "wl_privacy":
			h.Notice = lt(c, "account.watchlist_privacy_saved")
		}
		switch c.QueryParam("e") {
		case "session":
			h.Error = lt(c, "error.no_session")
		case "throttle":
			h.Error = lt(c, "notice.too_many")
		case "avatar_size":
			h.Error = lt(c, "error.avatar_size")
		}
		oauthNotice(c, vf, &h.Notice, &h.Error)
		return showHome(c, http.StatusOK, s, h)
	}, mw...)
	e.POST("/account/password", func(c *echo.Context) error {
		s, ok := viewerSession(c, d)
		if !ok {
			return c.Redirect(http.StatusSeeOther, "/account/login")
		}
		ctx, cancel := timeout(c)
		defer cancel()
		ntok, err := v.ChangePassword(ctx, token(c), c.FormValue("current"), c.FormValue("password"))
		switch {
		case errors.Is(err, viewer.ErrThrottled):
			throttled(c)
			return showHome(c, http.StatusTooManyRequests, s, view.AccountHome{Error: lt(c, "notice.too_many")})
		case errors.Is(err, viewer.ErrInvalid):
			return showHome(c, http.StatusUnauthorized, s, view.AccountHome{Error: lt(c, "error.current_password")})
		case errors.Is(err, viewer.ErrPassword):
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{Error: lt(c, "error.password_len")})
		case errors.Is(err, viewer.ErrNoSession):
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login")
		case err != nil:
			return err
		}
		setCookie(c, ntok, 0)
		return c.Redirect(http.StatusSeeOther, "/account?ok=password")
	}, mw...)

	// L3, этап 1 (ADR 0016): никнейм и свои сессии. Без сессии — на вход; владелец только из cookie.
	withSession := func(f func(c *echo.Context, s viewer.Session) error) echo.HandlerFunc {
		return func(c *echo.Context) error {
			s, ok := viewerSession(c, d)
			if !ok {
				setCookie(c, "", -1)
				return c.Redirect(http.StatusSeeOther, "/account/login")
			}
			return f(c, s)
		}
	}
	registerProgress(e, vf, d, mw, csrfTok)
	registerRatings(e, vf, d, mw)
	registerFollows(e, vf, d, mw)
	registerInAppNotifications(e, vf, d, mw)
	registerFavorites(e, vf, d, mw)
	registerWatchlist(e, vf, d, mw)
	registerSelfService(e, vf, d, mw, showHome)
	registerUserMutes(e, vf, d, mw)
	registerOAuth(e, vf, d, mw, showHome)
	e.POST("/account/watch-prefs", withSession(func(c *echo.Context, _ viewer.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		err := v.SetWatchPrefs(ctx, token(c), c.FormValue("remember") == "1", c.FormValue("show_continue") == "1")
		switch {
		case errors.Is(err, viewer.ErrNoSession):
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login")
		case err != nil:
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=prefs")
	}), mw...)
	e.POST("/account/nickname", withSession(func(c *echo.Context, s viewer.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		in := c.FormValue("nickname")
		if len(in) > 200 {
			in = in[:200]
		}
		_, err := v.SetNickname(ctx, token(c), in)
		switch {
		case errors.Is(err, viewer.ErrNickname):
			return showHome(c, http.StatusUnprocessableEntity, s, view.AccountHome{NickInput: in, NickError: lt(c, "error.nickname_rules")})
		case errors.Is(err, viewer.ErrNicknameTaken):
			return showHome(c, http.StatusConflict, s, view.AccountHome{NickInput: in, NickError: lt(c, "error.nick_taken")})
		case errors.Is(err, viewer.ErrNoSession):
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login")
		case err != nil:
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=nick")
	}), mw...)
	e.POST("/account/sessions/:id/revoke", withSession(func(c *echo.Context, _ viewer.Session) error {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			return c.Redirect(http.StatusSeeOther, "/account?e=session")
		}
		ctx, cancel := timeout(c)
		defer cancel()
		cur, err := v.RevokeSession(ctx, token(c), id)
		switch {
		case errors.Is(err, viewer.ErrNotFound):
			return c.Redirect(http.StatusSeeOther, "/account?e=session")
		case errors.Is(err, viewer.ErrNoSession):
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login")
		case err != nil:
			return err
		}
		if cur {
			setCookie(c, "", -1)
			return c.Redirect(http.StatusSeeOther, "/account/login?ok=out")
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=session")
	}), mw...)
	e.POST("/account/sessions/revoke-others", withSession(func(c *echo.Context, _ viewer.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if _, err := v.RevokeOtherSessions(ctx, token(c)); err != nil && !errors.Is(err, viewer.ErrNoSession) {
			return err
		}
		return c.Redirect(http.StatusSeeOther, "/account?ok=others")
	}), mw...)
	e.POST("/account/logout-all", withSession(func(c *echo.Context, _ viewer.Session) error {
		ctx, cancel := timeout(c)
		defer cancel()
		if _, err := v.LogoutAll(ctx, token(c)); err != nil && !errors.Is(err, viewer.ErrNoSession) {
			return err
		}
		setCookie(c, "", -1)
		return c.Redirect(http.StatusSeeOther, "/account/login?ok=outall")
	}), mw...)
	registerAccountProfile(e, vf, d, mw, showHome, withSession, setCookie)
	registerViewerAppeals(e, vf, d, mw, csrfTok)
}

// displayName — как показать зрителя в шапке: никнейм или «Аккаунт».
func adminDisplayName(s viewer.Session) string {
	if s.Nickname != "" {
		return s.Nickname
	}
	return "Аккаунт"
}

func displayName(c *echo.Context, s viewer.Session) string {
	if s.Nickname != "" {
		return s.Nickname
	}
	return lt(c, "page.account")
}

var inviteStates = map[string]string{"open": "ждёт регистрации", "used": "использовано", "revoked": "отозвано", "expired": "истекло"}

func registerAdminViewers(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar,
	page func(string) view.Page,
	reauth func(*echo.Context, string) (bool, error),
) {
	av := k.d.AdminViewers
	if av == nil {
		return
	}
	actor := func(c *echo.Context, s auth.Session) viewer.Actor {
		a := k.actor(c, s)
		return viewer.Actor{ID: a.ID, Name: a.Name, IP: a.IP}
	}
	show := func(c *echo.Context, s auth.Session, code int, m view.AdminViewers) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		inv, err := av.Invites(ctx)
		if err != nil {
			return err
		}
		vs, err := av.Viewers(ctx)
		if err != nil {
			return err
		}
		m.Bar = bar(c, s, "viewers")
		m.MailOn = k.d.MailOn
		if m.Notice == "" {
			m.Notice = adminNotices[c.QueryParam("ok")]
		}
		if m.Error == "" {
			m.Error = adminErrors[c.QueryParam("e")]
		}
		now := time.Now()
		for _, r := range inv {
			st := "open"
			switch {
			case r.UsedAt.Valid:
				st = "used"
			case r.RevokedAt.Valid:
				st = "revoked"
			case !now.Before(r.ExpiresAt.Time):
				st = "expired"
			}
			m.Invites = append(m.Invites, view.AdminInvite{ID: r.ID, Email: r.Email, Created: fmtTime(r.CreatedAt.Time), Expires: fmtTime(r.ExpiresAt.Time),
				By: r.CreatedBy, StateLabel: inviteStates[st], CanRevoke: st == "open"})
		}
		for _, r := range vs {
			m.Viewers = append(m.Viewers, view.AdminViewer{ID: r.ID, Email: r.Email, Nickname: r.Nickname, Created: fmtTime(r.CreatedAt.Time), Disabled: r.Disabled, Confirmed: r.EmailConfirmed, Sessions: r.ActiveSessions})
		}
		m.ActionPasskey = k.actionPasskeyOn()
		return render(c, code, templates.AdminViewersPage(page("Зрители"), m))
	}
	e.GET("/admin/viewers", h(func(c *echo.Context, s auth.Session) error {
		return show(c, s, http.StatusOK, view.AdminViewers{})
	}), k.mw...)
	e.POST("/admin/viewers/invites", h(func(c *echo.Context, s auth.Session) error {
		// ADR 0021: приглашение выдаёт доступ к просмотру — повторный код до любых изменений.
		if ok, err := reauth(c, "/admin/viewers"); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		email := c.FormValue("email")
		inv, err := av.CreateInvite(ctx, actor(c, s), email)
		switch {
		case errors.Is(err, viewer.ErrEmail):
			return show(c, s, http.StatusUnprocessableEntity, view.AdminViewers{Error: "Неверный адрес электронной почты.", Email: email})
		case errors.Is(err, viewer.ErrExists):
			return show(c, s, http.StatusConflict, view.AdminViewers{Error: "С этим адресом аккаунт уже есть.", Email: email})
		case err != nil:
			return err
		}
		return show(c, s, http.StatusOK, view.AdminViewers{NewLink: inv.Link, NewSent: inv.Sent})
	}), k.mw...)
	// confirm — если не nil, действие требует повторного TOTP или ключа (ADR 0021 / 0064).
	act := func(do func(ctx context.Context, a viewer.Actor, id int64) error, ok string, confirm func(int64) (action, target string, params map[string]any)) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			vid, err := id(c, "id")
			if err != nil {
				return err
			}
			if confirm != nil {
				action, typ, params := confirm(vid)
				if okc, err := k.confirmCritical(c, action, typ, vid, params, reauth, "/admin/viewers", func(code int, key string) error {
					if code == http.StatusTooManyRequests {
						c.Response().Header().Set("Retry-After", "900")
					}
					return redirect(c, "/admin/viewers", "e", key)
				}); !okc {
					return err
				}
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = do(ctx, actor(c, s), vid)
			if errors.Is(err, viewer.ErrNotFound) {
				return redirect(c, "/admin/viewers", "e", "nochange")
			}
			if err != nil {
				return err
			}
			return redirect(c, "/admin/viewers", "ok", ok)
		})
	}
	e.POST("/admin/viewers/invites/:id/revoke", act(av.RevokeInvite, "invite_revoked", nil), k.mw...)
	e.POST("/admin/viewers/:id/disable", act(func(ctx context.Context, a viewer.Actor, id int64) error {
		return av.SetDisabled(ctx, a, id, true)
	}, "viewer_disabled", func(int64) (string, string, map[string]any) {
		return auth.ActionViewerDisable, auth.TargetViewerUser, map[string]any{"disabled": true}
	}), k.mw...)
	e.POST("/admin/viewers/:id/enable", act(func(ctx context.Context, a viewer.Actor, id int64) error {
		return av.SetDisabled(ctx, a, id, false)
	}, "viewer_enabled", func(int64) (string, string, map[string]any) {
		return auth.ActionViewerEnable, auth.TargetViewerUser, map[string]any{"disabled": false}
	}), k.mw...)
	e.POST("/admin/viewers/:id/sessions/revoke", act(func(ctx context.Context, a viewer.Actor, id int64) error {
		_, err := av.RevokeSessions(ctx, a, id)
		return err
	}, "viewer_sessions", nil), k.mw...)
	registerAdminProfiles(e, k, h, id, redirect, bar, page)
}

// loginURL — вход зрителя с возвратом на текущую страницу.
func loginURL(c *echo.Context) string {
	return "/account/login?" + url.Values{"next": {SafeNext(c.Request().URL.RequestURI())}}.Encode()
}

// headerViewer — при включённом auth_ui кладёт имя вошедшего зрителя в контекст запроса, чтобы шапка
// показала «Аккаунт»/никнейм вместо «Войти» (ADR 0016). Персональная страница не кэшируется общими кэшами.
func headerViewer(d Deps) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			p := c.Request().URL.Path
			if c.Request().Method != http.MethodGet || strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/media/") || strings.HasPrefix(p, "/admin") {
				return next(c)
			}
			if ck, err := c.Cookie(viewerCookieName(d.SecureCookies)); err != nil || ck.Value == "" {
				return next(c)
			}
			if s, ok := viewerSession(c, d); ok {
				h := c.Response().Header()
				h.Add("Vary", "Cookie")
				if h.Get("Cache-Control") == "" {
					h.Set("Cache-Control", "private, no-store")
				}
				ctx := view.WithViewerName(c.Request().Context(), adminDisplayName(s))
				if d.Flags.Enabled("in_app_notifications") && d.Notifications != nil {
					tctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
					n, err := d.Notifications.UnreadCount(tctx, s.UserID)
					cancel()
					if err == nil && n > 0 {
						ctx = view.WithUnreadNotifications(ctx, n)
					}
				}
				if d.Moderation != nil {
					tctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
					notices, err := d.Moderation.Active(tctx, s.UserID)
					cancel()
					if err == nil && len(notices) > 0 {
						ctx = view.WithSanctions(ctx, notices)
					}
				}
				c.SetRequest(c.Request().WithContext(ctx))
			}
			return next(c)
		}
	}
}
