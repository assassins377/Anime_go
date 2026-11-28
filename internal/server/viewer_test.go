package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/labstack/echo/v5"

	"goanime/internal/db"
	"goanime/internal/ratelimit"
	"goanime/internal/viewer"
)

// fakeViewers — аккаунты зрителей в памяти (реализует ViewerAuth и AdminViewers).
type fakeViewers struct {
	mu        sync.Mutex
	pass      map[string]string // email → пароль
	ids       map[string]int64
	disabled  map[string]bool
	sessions  map[string]string // токен → email
	invites   map[string]string // токен → email
	resets    map[string]string
	confirms  map[string]string // токен подтверждения → email
	unconf    map[string]bool   // email → не подтверждён
	throttle  bool
	mailOff   bool
	n         int
	log       []string
	resetReqs []string
	confReqs  []string
	sessIDs   map[string]int64              // токен → номер сессии (L3)
	nicks     map[string]string             // email → никнейм (L3)
	progress  map[int64]map[int64][2]int    // зритель → серия → {позиция, длительность} (ADR 0017)
	updated   map[int64]map[int64]time.Time // зритель → серия → время сохранения (ADR 0044)
	hidden    map[int64]map[int64]bool      // зритель → серия → скрыта с главной (ADR 0030)
	forget    map[string]bool               // email → не запоминать прогресс (ADR 0030)
	hideCont  map[string]bool               // email → скрыть блок на главной
	profID    map[string]string             // email → public_id (ADR 0054)
	profOn    map[string]bool               // email → profile_public
	bios      map[string]string             // email → bio
	avKeys    map[string]string             // email → avatar_key (одобренный)
	avPend    map[string]string             // email → avatar_pending_key (ADR 0076)
	avWhy     map[string]string             // email → avatar_reject_reason
	avLog     []string                      // журнал решений по аватарам
	clears    []string                      // журнал очистки профиля
	joined    map[string]time.Time          // email → created_at
	favPub    map[string]bool               // email → favorites_public (ADR 0056)
	wlPub     map[string]bool               // email → watchlist_public (ADR 0080)
}

func newFakeViewers() *fakeViewers {
	return &fakeViewers{pass: map[string]string{}, ids: map[string]int64{}, disabled: map[string]bool{}, sessions: map[string]string{},
		invites: map[string]string{}, resets: map[string]string{}, confirms: map[string]string{}, unconf: map[string]bool{}}
}

func (f *fakeViewers) tok() string {
	f.n++
	return strings.Repeat("v", 40) + fmt.Sprintf("%03d", f.n)
}

func (f *fakeViewers) add(email, pw string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pass[email] = pw
	f.ids[email] = int64(len(f.ids) + 1)
}

func (f *fakeViewers) Login(_ context.Context, email, pw, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.throttle {
		return "", viewer.ErrThrottled
	}
	if p, ok := f.pass[email]; !ok || p != pw || f.disabled[email] || f.unconf[email] {
		return "", viewer.ErrInvalid
	}
	t := f.tok()
	f.sessions[t] = email
	return t, nil
}

func (f *fakeViewers) Session(_ context.Context, tok string) (viewer.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok || f.disabled[e] {
		return viewer.Session{}, viewer.ErrNoSession
	}
	return viewer.Session{ID: f.sid(tok), UserID: f.ids[e], Email: e, Nickname: f.nicks[e], Confirmed: !f.unconf[e],
		RememberProgress: !f.forget[e], ShowContinue: !f.hideCont[e]}, nil
}

func (f *fakeViewers) Logout(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.sessions, tok)
	return nil
}

func (f *fakeViewers) InviteEmail(_ context.Context, tok string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if e, ok := f.invites[tok]; ok {
		return e, nil
	}
	return "", viewer.ErrToken
}

func (f *fakeViewers) Register(_ context.Context, tok, pw, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(pw) < 12 {
		return "", viewer.ErrPassword
	}
	e, ok := f.invites[tok]
	if !ok {
		return "", viewer.ErrToken
	}
	delete(f.invites, tok)
	f.pass[e] = pw
	f.ids[e] = int64(len(f.ids) + 1)
	t := f.tok()
	f.sessions[t] = e
	return t, nil
}

func (f *fakeViewers) RegisterOpen(_ context.Context, email, pw, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.mailOff {
		return "", viewer.ErrMail
	}
	if len(pw) < 12 {
		return "", viewer.ErrPassword
	}
	e := strings.ToLower(strings.TrimSpace(email))
	if !strings.Contains(e, "@") {
		return "", viewer.ErrEmail
	}
	if _, ok := f.pass[e]; ok {
		if !f.unconf[e] {
			return "", nil // confirmed/disabled — тот же успех без сессии
		}
		f.pass[e] = pw
		for t, em := range f.sessions {
			if em == e {
				delete(f.sessions, t)
			}
		}
	} else {
		f.pass[e] = pw
		f.ids[e] = int64(len(f.ids) + 1)
		f.unconf[e] = true
	}
	f.confirms[f.tok()] = e
	return "", nil
}

func (f *fakeViewers) ConfirmEmail(_ context.Context, tok string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.confirms[tok]
	if !ok {
		return "", viewer.ErrToken
	}
	delete(f.confirms, tok)
	delete(f.unconf, e)
	for t, em := range f.sessions {
		if em == e {
			delete(f.sessions, t)
		}
	}
	t := f.tok()
	f.sessions[t] = e
	return t, nil
}

func (f *fakeViewers) CheckConfirm(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.confirms[tok]; !ok {
		return viewer.ErrToken
	}
	return nil
}

func (f *fakeViewers) RequestConfirm(_ context.Context, email, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.confReqs = append(f.confReqs, email)
	e := strings.ToLower(strings.TrimSpace(email))
	if f.unconf[e] {
		f.confirms[f.tok()] = e
	}
	return nil
}

func (f *fakeViewers) RequestConfirmSession(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return viewer.ErrNoSession
	}
	if f.unconf[e] {
		f.confirms[f.tok()] = e
		f.confReqs = append(f.confReqs, e)
	}
	return nil
}

func (f *fakeViewers) RequestReset(_ context.Context, email, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resetReqs = append(f.resetReqs, email)
	if _, ok := f.pass[email]; ok {
		f.resets[f.tok()] = email
	}
	return nil
}

func (f *fakeViewers) CheckReset(_ context.Context, tok string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.resets[tok]; !ok {
		return viewer.ErrToken
	}
	return nil
}

func (f *fakeViewers) ResetPassword(_ context.Context, tok, pw, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.resets[tok]
	if !ok {
		return viewer.ErrToken
	}
	if len(pw) < 12 {
		return viewer.ErrPassword
	}
	delete(f.resets, tok)
	f.pass[e] = pw
	for t, se := range f.sessions {
		if se == e {
			delete(f.sessions, t)
		}
	}
	return nil
}

func (f *fakeViewers) ChangePassword(_ context.Context, tok, cur, next string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return "", viewer.ErrNoSession
	}
	if f.pass[e] != cur {
		return "", viewer.ErrInvalid
	}
	if len(next) < 12 {
		return "", viewer.ErrPassword
	}
	f.pass[e] = next
	for t, se := range f.sessions {
		if se == e {
			delete(f.sessions, t)
		}
	}
	t := f.tok()
	f.sessions[t] = e
	return t, nil
}

func (f *fakeViewers) CreateInvite(_ context.Context, a viewer.Actor, email string) (viewer.Invite, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := viewer.NormalizeEmail(email)
	if !ok {
		return viewer.Invite{}, viewer.ErrEmail
	}
	if _, ok := f.pass[e]; ok {
		return viewer.Invite{}, viewer.ErrExists
	}
	t := f.tok()
	f.invites[t] = e
	f.log = append(f.log, a.Name+" viewer.invite "+e)
	return viewer.Invite{ID: int64(f.n), Link: "https://hentaiplus.example/account/invite?t=" + t}, nil
}

func (f *fakeViewers) RevokeInvite(_ context.Context, a viewer.Actor, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, fmt.Sprintf("%s viewer.invite_revoke %d", a.Name, id))
	return nil
}

func (f *fakeViewers) Invites(context.Context) ([]db.ListViewerInvitesRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListViewerInvitesRow
	for _, e := range f.invites {
		out = append(out, db.ListViewerInvitesRow{ID: 1, Email: e, CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true},
			ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}, CreatedBy: "owner"})
	}
	return out, nil
}

func (f *fakeViewers) Viewers(context.Context) ([]db.ListViewersRow, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []db.ListViewersRow
	for e, id := range f.ids {
		out = append(out, db.ListViewersRow{ID: id, Email: e, Disabled: f.disabled[e], EmailConfirmed: !f.unconf[e], CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}})
	}
	return out, nil
}

func (f *fakeViewers) SetDisabled(_ context.Context, a viewer.Actor, id int64, d bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for e, i := range f.ids {
		if i == id {
			f.disabled[e] = d
			f.log = append(f.log, fmt.Sprintf("%s viewer.disable=%v %d", a.Name, d, id))
			return nil
		}
	}
	return viewer.ErrNotFound
}

func (f *fakeViewers) RevokeSessions(_ context.Context, a viewer.Actor, id int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for t, e := range f.sessions {
		if f.ids[e] == id {
			delete(f.sessions, t)
			n++
		}
	}
	f.log = append(f.log, fmt.Sprintf("%s viewer.sessions_revoke %d", a.Name, id))
	return n, nil
}

func viewerClient(t *testing.T, edit func(*Deps)) (*adminClient, *fakeViewers) {
	t.Helper()
	fv := newFakeViewers()
	root := hlsDir(t)
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Viewers, d.AdminViewers = fv, fv
		d.Playback, d.HLS = fakePlayback{}, root
		if edit != nil {
			edit(d)
		}
	})
	fa.hasTOTP = true
	return c, fv
}

func (c *adminClient) viewerLogin(email, pw, next string) *httptest.ResponseRecorder {
	g := c.get("/account/login")
	if g.Code != http.StatusOK {
		c.t.Fatalf("GET /account/login: %d", g.Code)
	}
	return c.post("/account/login", url.Values{"_csrf": {csrfFrom(c.t, g.Body.String())}, "email": {email}, "password": {pw}, "next": {next}}, nil)
}

func loginFailSnap(r *httptest.ResponseRecorder) struct {
	code   int
	fail   bool
	cookie bool
	retry  string
} {
	ck := false
	for _, set := range r.Result().Cookies() {
		if set.Name == viewerCookieSecure && set.MaxAge >= 0 && set.Value != "" {
			ck = true
		}
	}
	return struct {
		code   int
		fail   bool
		cookie bool
		retry  string
	}{r.Code, strings.Contains(r.Body.String(), viewerFailMsg), ck, r.Header().Get("Retry-After")}
}

func TestViewerLoginCookieAndEnumeration(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("off@example.com", "correct horse battery")
	fv.disabled["off@example.com"] = true
	fv.add("wait@example.com", "correct horse battery")
	fv.unconf["wait@example.com"] = true
	// Неизвестный адрес, неверный пароль, заблокированный и неподтверждённый — один ответ.
	unknown := loginFailSnap(c.viewerLogin("nobody@example.com", "whatever password", ""))
	wrong := loginFailSnap(c.viewerLogin("a@example.com", "wrong password!!", ""))
	disabled := loginFailSnap(c.viewerLogin("off@example.com", "correct horse battery", ""))
	unconf := loginFailSnap(c.viewerLogin("wait@example.com", "correct horse battery", ""))
	if unknown != wrong || unknown != disabled || unknown != unconf {
		t.Fatalf("ответы различаются: unknown=%+v wrong=%+v disabled=%+v unconf=%+v", unknown, wrong, disabled, unconf)
	}
	if unknown.code != http.StatusUnauthorized || !unknown.fail || unknown.cookie || unknown.retry != "" {
		t.Fatalf("не тот эталон отказа: %+v", unknown)
	}
	r := c.viewerLogin("a@example.com", "correct horse battery", "/anime/x/1")
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/anime/x/1" {
		t.Fatalf("вход: %d %s", r.Code, r.Header().Get("Location"))
	}
	ck := c.cookies[viewerCookieSecure]
	if ck == nil || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/" || ck.Domain != "" {
		t.Fatalf("cookie: %+v", ck)
	}
	if c.cookies[adminCookieSecure] != nil {
		t.Fatal("вход зрителя выдал cookie администратора")
	}
	// Сессия зрителя не открывает админку.
	if r := c.get("/admin/viewers"); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("админка с cookie зрителя: %d %s", r.Code, r.Header().Get("Location"))
	}
	// Внешний next не принимается.
	c2, fv2 := viewerClient(t, nil)
	fv2.add("a@example.com", "correct horse battery")
	if r := c2.viewerLogin("a@example.com", "correct horse battery", "//evil.example/"); r.Header().Get("Location") != "/" {
		t.Fatalf("open redirect: %s", r.Header().Get("Location"))
	}
}

func TestViewerCSRFAndOrigin(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	if r := c.post("/account/login", url.Values{"email": {"a@example.com"}, "password": {"correct horse battery"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	g := c.get("/account/login")
	tok := csrfFrom(t, g.Body.String())
	for _, h := range []map[string]string{{"Sec-Fetch-Site": "cross-site"}, {"Origin": "https://evil.example"}} {
		if r := c.post("/account/login", url.Values{"_csrf": {tok}, "email": {"a@example.com"}, "password": {"correct horse battery"}}, h); r.Code != http.StatusForbidden {
			t.Fatalf("%v: %d", h, r.Code)
		}
	}
	if len(fv.sessions) != 0 {
		t.Fatal("сессия создана в обход CSRF")
	}
}

func TestViewerThrottle(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.throttle = true
	r := c.viewerLogin("a@example.com", "x", "")
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Fatalf("лимит: %d %v", r.Code, r.Header())
	}
}

// TestViewerInviteFlow — ссылка из письма вне age gate, токен уходит из адреса; регистрация; повтор ссылки.
func TestViewerInviteFlow(t *testing.T) {
	c, fv := viewerClient(t, nil)
	inv, _ := fv.CreateInvite(context.Background(), viewer.Actor{Name: "owner"}, "New@Example.com")
	u, _ := url.Parse(inv.Link)
	// Без cookie возраста: ссылка работает (только переносит токен), форма — уже за барьером.
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u.RequestURI(), nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/account/register" || strings.Contains(rec.Header().Get("Location"), "t=") {
		t.Fatalf("ссылка: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	r := c.get(u.RequestURI())
	if r.Code != http.StatusSeeOther {
		t.Fatalf("ссылка: %d", r.Code)
	}
	g := c.get("/account/register")
	if g.Code != 200 || !strings.Contains(g.Body.String(), "new@example.com") || g.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("форма: %d", g.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/account/register", url.Values{"_csrf": {csrf}, "password": {"correct horse battery"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("без согласия: %d", r.Code)
	}
	if r := c.post("/account/register", url.Values{"_csrf": {csrf}, "password": {"short"}, "adult": {"1"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("короткий пароль: %d", r.Code)
	}
	if r := c.post("/account/register", url.Values{"_csrf": {csrf}, "password": {"correct horse battery"}, "adult": {"1"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=welcome" {
		t.Fatalf("регистрация: %d %s", r.Code, r.Header().Get("Location"))
	}
	if h := c.get("/account"); h.Code != 200 || !strings.Contains(h.Body.String(), "new@example.com") {
		t.Fatalf("аккаунт: %d", h.Code)
	}
	// Повтор той же ссылки — недействительна.
	c.get(u.RequestURI())
	if g := c.get("/account/register"); g.Code != http.StatusNotFound || strings.Contains(g.Body.String(), `name="password"`) {
		t.Fatalf("повтор: %d", g.Code)
	}
}

func TestViewerResetFlowNoEnumeration(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	body := func(email string) (int, string) {
		g := c.get("/account/password/forgot")
		r := c.post("/account/password/forgot", url.Values{"_csrf": {csrfFrom(t, g.Body.String())}, "email": {email}}, nil)
		b := r.Body.String()
		i := strings.Index(b, `role="status"`)
		return r.Code, b[i : i+200]
	}
	c1, b1 := body("a@example.com")
	c2, b2 := body("nobody@example.com")
	if c1 != 200 || c1 != c2 || b1 != b2 {
		t.Fatalf("ответы различаются: %d %d", c1, c2)
	}
	var tok string
	for k := range fv.resets {
		tok = k
	}
	c.get("/account/reset?t=" + tok)
	g := c.get("/account/password/reset")
	if g.Code != 200 {
		t.Fatalf("форма сброса: %d", g.Code)
	}
	if r := c.post("/account/password/reset", url.Values{"_csrf": {csrfFrom(t, g.Body.String())}, "password": {"brand new password"}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/login?ok=reset" {
		t.Fatalf("сброс: %d", r.Code)
	}
	c.get("/account/reset?t=" + tok)
	if g := c.get("/account/password/reset"); g.Code != http.StatusNotFound {
		t.Fatalf("повтор ссылки сброса: %d", g.Code)
	}
	if r := c.viewerLogin("a@example.com", "brand new password", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход с новым паролем: %d", r.Code)
	}
}

func TestViewerChangePasswordRotates(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	old := c.cookies[viewerCookieSecure].Value
	g := c.get("/account")
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/account/password", url.Values{"_csrf": {csrf}, "current": {"wrong"}, "password": {"another long password"}}, nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("неверный текущий: %d", r.Code)
	}
	if r := c.post("/account/password", url.Values{"_csrf": {csrf}, "current": {"correct horse battery"}, "password": {"another long password"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("смена: %d", r.Code)
	}
	if nw := c.cookies[viewerCookieSecure].Value; nw == old {
		t.Fatal("сессия не ротирована")
	}
	if _, err := fv.Session(context.Background(), old); err == nil {
		t.Fatal("старая сессия жива")
	}
}

// TestViewerHLS — зритель смотрит; выход, блокировка, отзыв сессий закрывают доступ сразу; лимит частоты.
func TestViewerHLS(t *testing.T) {
	c, fv := viewerClient(t, func(d *Deps) { d.HLSLimiter = ratelimit.New(0.001, 5, 100, nil) })
	fv.add("a@example.com", "correct horse battery")
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusForbidden {
		t.Fatalf("гость: %d", r.Code)
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != 200 || !strings.Contains(r.Body.String(), "EXTM3U") {
		t.Fatalf("зритель: %d", r.Code)
	}
	if r := c.get("/media/hls/2/master.m3u8"); r.Code != http.StatusNotFound {
		t.Fatalf("неготовый эпизод: %d", r.Code)
	}
	_ = fv.SetDisabled(context.Background(), viewer.Actor{}, fv.ids["a@example.com"], true)
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusForbidden {
		t.Fatalf("заблокирован: %d", r.Code)
	}
	_ = fv.SetDisabled(context.Background(), viewer.Actor{}, fv.ids["a@example.com"], false)
	r := c.get("/media/hls/1/master.m3u8")
	for i := 0; i < 5 && r.Code == 200; i++ {
		r = c.get("/media/hls/1/480p/seg_00000.m4s")
	}
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Fatalf("лимит HLS: %d", r.Code)
	}
	_, _ = fv.RevokeSessions(context.Background(), viewer.Actor{}, fv.ids["a@example.com"])
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusForbidden {
		t.Fatalf("после отзыва: %d", r.Code)
	}
}

func TestAdminViewersPage(t *testing.T) {
	c, fv := viewerClient(t, nil)
	login(t, c)
	g := c.get("/admin/viewers")
	if g.Code != 200 {
		t.Fatalf("раздел: %d", g.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	r := c.post("/admin/viewers/invites", url.Values{"_csrf": {csrf}, "email": {"tester@example.com"}, "code": {"654321"}}, nil)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "/account/invite?t=") || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("приглашение: %d", r.Code)
	}
	if r := c.post("/admin/viewers/invites", url.Values{"_csrf": {csrf}, "email": {"bad"}, "code": {"654321"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("неверный адрес: %d", r.Code)
	}
	fv.add("x@example.com", "correct horse battery")
	if r := c.post(fmt.Sprintf("/admin/viewers/%d/disable", fv.ids["x@example.com"]), url.Values{"_csrf": {csrf}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("блокировка: %d", r.Code)
	}
	if r := c.post("/admin/viewers/999/disable", url.Values{"_csrf": {csrf}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "e=") {
		t.Fatalf("чужой id: %d %s", r.Code, r.Header().Get("Location"))
	}
	if len(fv.log) < 2 || !strings.HasPrefix(fv.log[0], "owner viewer.invite") {
		t.Fatalf("журнал: %v", fv.log)
	}
}

func TestPlayerGuestLoginLink(t *testing.T) {
	d := Deps{Admin: &fakeAdmin{sessions: map[string]bool{}}, Viewers: newFakeViewers(), Playback: fakePlayback{}, HLS: hlsDir(t)}
	ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/anime/x/1", nil), httptest.NewRecorder())
	if p := playerFor(ctx, d, 1); p.State != "guest" || p.Login != "/account/login?next=%2Fanime%2Fx%2F1" {
		t.Fatalf("%+v", p)
	}
}
