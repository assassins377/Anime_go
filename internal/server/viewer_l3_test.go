package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/viewer"
)

// Fake-реализация L3-методов (ADR 0016): номера сессий и никнеймы в памяти.

func (f *fakeViewers) sid(tok string) int64 {
	if f.sessIDs == nil {
		f.sessIDs = map[string]int64{}
	}
	if id, ok := f.sessIDs[tok]; ok {
		return id
	}
	id := int64(len(f.sessIDs) + 100)
	f.sessIDs[tok] = id
	return id
}

func (f *fakeViewers) SetWatchPrefs(_ context.Context, tok string, remember, show bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return viewer.ErrNoSession
	}
	if f.forget == nil {
		f.forget = map[string]bool{}
	}
	if f.hideCont == nil {
		f.hideCont = map[string]bool{}
	}
	f.forget[e] = !remember
	f.hideCont[e] = !show
	return nil
}

func (f *fakeViewers) SetNickname(_ context.Context, tok, nick string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return "", viewer.ErrNoSession
	}
	n, err := viewer.NormalizeNickname(nick)
	if err != nil {
		return "", err
	}
	if f.nicks == nil {
		f.nicks = map[string]string{}
	}
	for oe, on := range f.nicks {
		if oe != e && n != "" && strings.EqualFold(on, n) {
			return "", viewer.ErrNicknameTaken
		}
	}
	f.nicks[e] = n
	return n, nil
}

func (f *fakeViewers) Sessions(_ context.Context, tok string) ([]viewer.SessionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return nil, viewer.ErrNoSession
	}
	var out []viewer.SessionInfo
	for t, se := range f.sessions {
		if se == e {
			out = append(out, viewer.SessionInfo{ID: f.sid(t), Device: "Firefox · Linux", Current: t == tok})
		}
	}
	return out, nil
}

func (f *fakeViewers) RevokeSession(_ context.Context, tok string, id int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return false, viewer.ErrNoSession
	}
	for t, se := range f.sessions {
		if se == e && f.sid(t) == id {
			delete(f.sessions, t)
			return t == tok, nil
		}
	}
	return false, viewer.ErrNotFound
}

func (f *fakeViewers) RevokeOtherSessions(_ context.Context, tok string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return 0, viewer.ErrNoSession
	}
	var n int64
	for t, se := range f.sessions {
		if se == e && t != tok {
			delete(f.sessions, t)
			n++
		}
	}
	return n, nil
}

func (f *fakeViewers) LogoutAll(_ context.Context, tok string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e, ok := f.sessions[tok]
	if !ok {
		return 0, viewer.ErrNoSession
	}
	var n int64
	for t, se := range f.sessions {
		if se == e {
			delete(f.sessions, t)
			n++
		}
	}
	return n, nil
}

// loginOther — ещё один вход того же или другого зрителя в обход HTTP (другое устройство).
func (f *fakeViewers) loginOther(email string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.tok()
	f.sessions[t] = email
	return t
}

func TestViewerNickname(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	csrf := csrfFrom(t, c.get("/account").Body.String())
	if r := c.post("/account/nickname", url.Values{"nickname": {"Nya"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	for _, bad := range []string{"ab", "admin", "<script>", "Nyaша", "_lead", strings.Repeat("x", 25)} {
		r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {bad}}, nil)
		if r.Code != http.StatusUnprocessableEntity || strings.Contains(r.Body.String(), "<script>") {
			t.Fatalf("%q: %d", bad, r.Code)
		}
	}
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"  Neko_Fan  "}}, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=nick" {
		t.Fatalf("сохранение: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fv.nicks["a@example.com"] != "Neko_Fan" {
		t.Fatalf("никнейм: %q", fv.nicks["a@example.com"])
	}
	if b := c.get("/account").Body.String(); !strings.Contains(b, `value="Neko_Fan"`) {
		t.Fatal("никнейм не показан")
	}
	// Занятый (без регистра) — 409 у другого зрителя.
	fv.nicks["b@example.com"] = "Kitsune"
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"kitsune"}}, nil); r.Code != http.StatusConflict {
		t.Fatalf("занят: %d", r.Code)
	}
	// Убрать.
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {""}}, nil); r.Code != http.StatusSeeOther || fv.nicks["a@example.com"] != "" {
		t.Fatalf("убрать: %d", r.Code)
	}
	// Без сессии — на вход.
	delete(c.cookies, viewerCookieSecure)
	if r := c.post("/account/nickname", url.Values{"_csrf": {csrf}, "nickname": {"Neko"}}, nil); r.Header().Get("Location") != "/account/login" {
		t.Fatalf("гость: %d %s", r.Code, r.Header().Get("Location"))
	}
}

// TestViewerOwnSessions — список, завершение одного (чужой номер — как несуществующий), остальных и всех.
func TestViewerOwnSessions(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.add("b@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	cur := c.cookies[viewerCookieSecure].Value
	other := fv.loginOther("a@example.com")
	other2 := fv.loginOther("a@example.com")
	foreign := fv.loginOther("b@example.com")
	g := c.get("/account")
	body := g.Body.String()
	csrf := csrfFrom(t, body)
	if g.Header().Get("Cache-Control") != "no-store" || strings.Count(body, "account-session\"") != 3 || !strings.Contains(body, "это устройство") {
		t.Fatalf("список: %s", g.Header().Get("Cache-Control"))
	}
	if strings.Contains(body, fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(cur))) {
		t.Fatal("кнопка завершения текущей сессии")
	}
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(other)), url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	// IDOR: номер сессии другого зрителя.
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(foreign)), url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?e=session" {
		t.Fatalf("чужая: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), foreign); err != nil {
		t.Fatal("чужая сессия завершена")
	}
	for _, bad := range []string{"0", "-1", "abc", "99999999999999999999"} {
		if r := c.post("/account/sessions/"+bad+"/revoke", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?e=session" {
			t.Fatalf("%s: %d", bad, r.Code)
		}
	}
	if r := c.post(fmt.Sprintf("/account/sessions/%d/revoke", fv.sid(other)), url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?ok=session" {
		t.Fatalf("своя: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), other); err == nil {
		t.Fatal("сессия жива")
	}
	if r := c.post("/account/sessions/revoke-others", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account?ok=others" {
		t.Fatalf("остальные: %d", r.Code)
	}
	if _, err := fv.Session(context.Background(), other2); err == nil {
		t.Fatal("other2 жива")
	}
	if _, err := fv.Session(context.Background(), cur); err != nil {
		t.Fatal("текущая завершена")
	}
	if r := c.post("/account/logout-all", url.Values{"_csrf": {csrf}}, nil); r.Header().Get("Location") != "/account/login?ok=outall" {
		t.Fatalf("везде: %d %s", r.Code, r.Header().Get("Location"))
	}
	if _, err := fv.Session(context.Background(), cur); err == nil {
		t.Fatal("текущая жива после выхода везде")
	}
	if _, err := fv.Session(context.Background(), foreign); err != nil {
		t.Fatal("выход везде задел другого зрителя")
	}
	if r := c.get("/account"); r.Code != http.StatusSeeOther {
		t.Fatalf("после выхода: %d", r.Code)
	}
}

// TestViewerHeaderAuthUI — «Войти»/никнейм в шапке только при auth_ui; персональная шапка не кэшируется.
func TestViewerHeaderAuthUI(t *testing.T) {
	off, fv0 := viewerClient(t, nil)
	fv0.add("a@example.com", "correct horse battery")
	off.viewerLogin("a@example.com", "correct horse battery", "")
	if b := off.get("/").Body.String(); strings.Contains(b, `href="/account"`) || strings.Contains(b, `href="/account/login"`) {
		t.Fatal("ссылки аккаунта при выключенном auth_ui")
	}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"auth_ui": {Default: true}}}
	})
	fv.add("a@example.com", "correct horse battery")
	if b := c.get("/").Body.String(); !strings.Contains(b, `href="/account/login"`) {
		t.Fatal("нет «Войти» для гостя")
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	fv.nicks = map[string]string{"a@example.com": "Neko"}
	r := c.get("/")
	if !strings.Contains(r.Body.String(), `href="/account"`) || strings.Contains(r.Body.String(), `href="/account/login"`) {
		t.Fatal("нет ссылки на аккаунт")
	}
	if !strings.Contains(r.Header().Get("Cache-Control"), "no-store") || !strings.Contains(r.Header().Get("Vary"), "Cookie") {
		t.Fatalf("кэш: %v", r.Header())
	}
}

// TestProjectFlagsLoginOpenRegistration — включённые auth_ui, feedback и open_registration
// из config/flags.yaml открывают форму регистрации и ссылку «Создать аккаунт» на входе
// (ADR 0075). На главной прямой ссылки на регистрацию по-прежнему нет.
func TestProjectFlagsLoginOpenRegistration(t *testing.T) {
	fl, err := flags.Load("../../config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !fl.Enabled("auth_ui") || !fl.Enabled("feedback") || !fl.Enabled("open_registration") {
		t.Fatal("ожидались auth_ui, feedback и open_registration включёнными")
	}
	c, _ := viewerClient(t, func(d *Deps) {
		d.Flags = fl
		d.Feedback = newFakeFeedback()
	})
	home := c.get("/").Body.String()
	if !strings.Contains(home, `href="/account/login"`) || !strings.Contains(home, "Войти") {
		t.Fatal("на главной нет кнопки «Войти»")
	}
	if !strings.Contains(home, `href="/feedback"`) || !strings.Contains(home, "Обратная связь") {
		t.Fatal("на главной нет ссылки «Обратная связь»")
	}
	if strings.Contains(home, `href="/account/register"`) {
		t.Fatal("на главной ссылка на регистрацию")
	}
	login := c.get("/account/login").Body.String()
	if !strings.Contains(login, `href="/account/register"`) || !strings.Contains(login, "Создать аккаунт") {
		t.Fatal("на входе нет ссылки «Создать аккаунт»")
	}
	if strings.Contains(login, "только по приглашению") {
		t.Fatal("на входе остался текст про приглашение")
	}
	r := c.get("/account/register")
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `name="email"`) {
		t.Fatalf("открытая регистрация: %d", r.Code)
	}
}

// L3, этап 3 (ADR 0018): открытая регистрация за флагом, подтверждение email, HLS только подтверждённым.

func TestViewerOpenRegistrationFlag(t *testing.T) {
	// Без флага — без приглашения 404.
	c, _ := viewerClient(t, nil)
	r := c.get("/account/register")
	if r.Code != http.StatusNotFound || !strings.Contains(r.Body.String(), "недействительна") {
		t.Fatalf("без флага: %d", r.Code)
	}
	if b := c.get("/account/login").Body.String(); strings.Contains(b, `href="/account/register"`) || !strings.Contains(b, "только по приглашению") {
		t.Fatal("на входе не должно быть открытой регистрации")
	}
	// С флагом — форма с редактируемым email.
	c2, fv := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"open_registration": {Default: true}}}
	})
	g := c2.get("/account/register")
	if g.Code != 200 || !strings.Contains(g.Body.String(), `name="email"`) {
		t.Fatalf("открытая форма: %d", g.Code)
	}
	r = c2.post("/account/register", url.Values{
		"_csrf": {csrfFrom(c2.t, g.Body.String())}, "email": {"new@example.com"}, "password": {"correct horse battery"}, "adult": {"1"},
	}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/login?ok=checkmail" {
		t.Fatalf("регистрация: %d %s", r.Code, r.Header().Get("Location"))
	}
	if !fv.unconf["new@example.com"] {
		t.Fatal("аккаунт должен быть неподтверждённым")
	}
	if c2.cookies[viewerCookieSecure] != nil {
		t.Fatal("после открытой регистрации выдана сессия")
	}
	// Занятый подтверждённый — тот же редирект и без сессии (нет перечисления).
	fv.add("taken@example.com", "correct horse battery")
	g = c2.get("/account/register")
	r = c2.post("/account/register", url.Values{
		"_csrf": {csrfFrom(c2.t, g.Body.String())}, "email": {"taken@example.com"}, "password": {"correct horse battery"}, "adult": {"1"},
	}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/login?ok=checkmail" {
		t.Fatalf("занятый: %d %s", r.Code, r.Header().Get("Location"))
	}
	if c2.cookies[viewerCookieSecure] != nil {
		t.Fatal("занятый: выдана сессия")
	}
	// Без почты — 503.
	c3, fv3 := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"open_registration": {Default: true}}}
	})
	fv3.mailOff = true
	g = c3.get("/account/register")
	r = c3.post("/account/register", url.Values{
		"_csrf": {csrfFrom(c3.t, g.Body.String())}, "email": {"x@example.com"}, "password": {"correct horse battery"}, "adult": {"1"},
	}, nil)
	if r.Code != http.StatusServiceUnavailable {
		t.Fatalf("без почты: %d", r.Code)
	}
}

func TestViewerOpenRegistrationNoEnumeration(t *testing.T) {
	_, fv := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"open_registration": {Default: true}}}
	})
	fv.add("taken@example.com", "correct horse battery")
	fv.disabled["off@example.com"] = true
	fv.pass["off@example.com"] = "correct horse battery"
	fv.ids["off@example.com"] = 7
	fv.unconf["again@example.com"] = true
	fv.pass["again@example.com"] = "old password 12"
	fv.ids["again@example.com"] = 8
	type snap struct {
		code      int
		loc       string
		hasSess   bool
		setCookie bool
		maxAge    int
		httpOnly  bool
		secure    bool
		sameSite  http.SameSite
		login     struct {
			code   int
			fail   bool
			cookie bool
			retry  string
		}
	}
	const attackerPW = "attacker chosen 12"
	run := func(email string) snap {
		t.Helper()
		// Чистый клиент, чтобы cookie прошлого исхода не путались.
		c2, _ := viewerClient(t, func(d *Deps) {
			d.Flags = flags.File{Flags: map[string]flags.Flag{"open_registration": {Default: true}}}
			d.Viewers, d.AdminViewers = fv, fv
		})
		g := c2.get("/account/register")
		r := c2.post("/account/register", url.Values{
			"_csrf": {csrfFrom(t, g.Body.String())}, "email": {email}, "password": {attackerPW}, "adult": {"1"},
		}, nil)
		ck := c2.cookies[viewerCookieSecure]
		s := snap{code: r.Code, loc: r.Header().Get("Location"), hasSess: ck != nil}
		for _, set := range r.Result().Cookies() {
			if set.Name == viewerCookieSecure && set.MaxAge >= 0 && set.Value != "" {
				s.setCookie, s.maxAge, s.httpOnly, s.secure, s.sameSite = true, set.MaxAge, set.HttpOnly, set.Secure, set.SameSite
			}
		}
		// Вход с только что введённым паролем не должен выдавать, был ли адрес уже занят.
		s.login = loginFailSnap(c2.viewerLogin(email, attackerPW, ""))
		return s
	}
	a := run("fresh@example.com")
	b := run("again@example.com")
	c1 := run("taken@example.com")
	d := run("off@example.com")
	if a != b || a != c1 || a != d {
		t.Fatalf("ответы различаются:\n new=%+v\n retry=%+v\n taken=%+v\n disabled=%+v", a, b, c1, d)
	}
	if a.code != http.StatusSeeOther || a.loc != "/account/login?ok=checkmail" || a.hasSess || a.setCookie {
		t.Fatalf("не тот эталон: %+v", a)
	}
	if a.login.code != http.StatusUnauthorized || !a.login.fail || a.login.cookie || a.login.retry != "" {
		t.Fatalf("вход после регистрации: %+v", a.login)
	}
}

func TestViewerEmailConfirmAndHLS(t *testing.T) {
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{"open_registration": {Default: true}}}
	})
	g := c.get("/account/register")
	reg := c.post("/account/register", url.Values{
		"_csrf": {csrfFrom(c.t, g.Body.String())}, "email": {"u@example.com"}, "password": {"correct horse battery"}, "adult": {"1"},
	}, nil)
	if reg.Header().Get("Location") != "/account/login?ok=checkmail" || c.cookies[viewerCookieSecure] != nil {
		t.Fatalf("после регистрации сессия или Location: %s cookie=%v", reg.Header().Get("Location"), c.cookies[viewerCookieSecure] != nil)
	}
	// Без сессии: /account → вход, HLS 403 (как у гостя и неподтверждённого).
	acc := c.get("/account")
	if acc.Code != http.StatusSeeOther || !strings.HasPrefix(acc.Header().Get("Location"), "/account/login") {
		t.Fatalf("аккаунт без сессии: %d %s", acc.Code, acc.Header().Get("Location"))
	}
	if r := c.get("/media/hls/1/master.m3u8"); r.Code != http.StatusForbidden {
		t.Fatalf("HLS неподтверждённого: %d", r.Code)
	}
	var ctok string
	for tkn, e := range fv.confirms {
		if e == "u@example.com" {
			ctok = tkn
		}
	}
	if ctok == "" {
		t.Fatal("нет токена подтверждения")
	}
	// Подтверждение по ссылке.
	c.get("/account/confirm?t=" + ctok)
	// GET только показывает кнопку и ничего не меняет (защита от login CSRF и предпросмотра ссылок).
	pg := c.get("/account/email/confirm")
	if pg.Code != http.StatusOK || !fv.unconf["u@example.com"] {
		t.Fatalf("GET подтвердил адрес: %d", pg.Code)
	}
	if _, ok := fv.confirms[ctok]; !ok {
		t.Fatal("GET погасил ссылку")
	}
	// POST без CSRF-токена — 403, адрес не подтверждён.
	if r := c.post("/account/email/confirm", url.Values{}, nil); r.Code != http.StatusForbidden || !fv.unconf["u@example.com"] {
		t.Fatalf("POST без CSRF: %d", r.Code)
	}
	r := c.post("/account/email/confirm", url.Values{"_csrf": {csrfFrom(c.t, pg.Body.String())}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=confirmed" {
		t.Fatalf("confirm: %d %s", r.Code, r.Header().Get("Location"))
	}
	if fv.unconf["u@example.com"] {
		t.Fatal("всё ещё неподтверждён")
	}
	acc = c.get("/account")
	if strings.Contains(acc.Body.String(), "ещё не подтверждён") {
		t.Fatal("баннер после подтверждения")
	}
	// Повтор ссылки — 404.
	c.get("/account/confirm?t=" + ctok)
	if r := c.get("/account/email/confirm"); r.Code != http.StatusNotFound {
		t.Fatalf("повтор: %d", r.Code)
	}
}

func TestViewerConfirmResendNoEnumeration(t *testing.T) {
	c, fv := viewerClient(t, nil)
	fv.add("a@example.com", "correct horse battery")
	fv.unconf["b@example.com"] = true
	fv.pass["b@example.com"] = "correct horse battery"
	fv.ids["b@example.com"] = 99
	g := c.get("/account/confirm/resend")
	csrf := csrfFrom(c.t, g.Body.String())
	r1 := c.post("/account/confirm/resend", url.Values{"_csrf": {csrf}, "email": {"nobody@example.com"}}, nil)
	r2 := c.post("/account/confirm/resend", url.Values{"_csrf": {csrfFrom(c.t, c.get("/account/confirm/resend").Body.String())}, "email": {"a@example.com"}}, nil)
	r3 := c.post("/account/confirm/resend", url.Values{"_csrf": {csrfFrom(c.t, c.get("/account/confirm/resend").Body.String())}, "email": {"b@example.com"}}, nil)
	for i, r := range []*httptest.ResponseRecorder{r1, r2, r3} {
		if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/confirm/resend?ok=sent" {
			t.Fatalf("%d: %d %s", i, r.Code, r.Header().Get("Location"))
		}
	}
	// Письмо только неподтверждённому.
	if len(fv.confReqs) != 3 {
		t.Fatalf("запросы: %v", fv.confReqs)
	}
	found := false
	for _, tkn := range fv.confirms {
		if tkn == "b@example.com" {
			found = true
		}
	}
	// confirms maps token→email
	for _, e := range fv.confirms {
		if e == "b@example.com" {
			found = true
		}
	}
	if !found {
		t.Fatal("неотправка неподтверждённому")
	}
}

func TestViewerConfirmCSRF(t *testing.T) {
	c, _ := viewerClient(t, nil)
	r := c.post("/account/confirm/resend", url.Values{"email": {"a@example.com"}}, nil)
	if r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
}
