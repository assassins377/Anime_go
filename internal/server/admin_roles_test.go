package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"goanime/internal/auth"
	"goanime/internal/flags"
	"goanime/internal/manage"
)

type fakeEnroll struct {
	throttle bool
	done     int
}

const fakeEnrollCode = "AAAABBBBCCCCDDDDEEEEFFFFGGGGHHHH"

func (f *fakeEnroll) EnrollGuard(context.Context, string) error {
	if f.throttle {
		return auth.ErrThrottled
	}
	return nil
}
func (f *fakeEnroll) EnrollCheck(_ context.Context, code string) (auth.EnrollUser, error) {
	if c, _ := auth.NormalizeEnrollCode(code); c != fakeEnrollCode || f.done > 0 {
		return auth.EnrollUser{}, auth.ErrEnrollCode
	}
	return auth.EnrollUser{ID: 7, Username: "mod1", Expires: time.Now().Add(10 * time.Minute)}, nil
}
func (f *fakeEnroll) EnrollOptions(ctx context.Context, code string) ([]byte, error) {
	if _, err := f.EnrollCheck(ctx, code); err != nil {
		return nil, err
	}
	return []byte(`{"publicKey":{"challenge":"ZW5y"}}`), nil
}
func (f *fakeEnroll) EnrollComplete(ctx context.Context, code, name string, body []byte, _ auth.Actor) (auth.EnrollUser, error) {
	u, err := f.EnrollCheck(ctx, code)
	if err != nil {
		return u, err
	}
	if string(body) != "good" {
		return u, auth.ErrInvalid
	}
	f.done++
	return u, nil
}

type fakeStaff struct {
	created []string
	toggles []string
	roles   []string
	roleErr error
}

func (f *fakeStaff) Staff(context.Context) ([]manage.StaffMember, error) {
	return []manage.StaffMember{
		{ID: 1, Username: "owner", Role: auth.RoleAdmin},
		{ID: 2, Username: "mod1", Role: auth.RoleModerator},
		{ID: 3, Username: "admin2", Role: auth.RoleAdmin},
	}, nil
}
func (f *fakeStaff) CreateModerator(_ context.Context, _ manage.Actor, u string) (int64, string, error) {
	f.created = append(f.created, u)
	return 2, "pw-" + strings.Repeat("x", 21), nil
}
func (f *fakeStaff) SetModeratorDisabled(_ context.Context, _ manage.Actor, id int64, disabled bool) error {
	if disabled {
		f.toggles = append(f.toggles, "disable:"+strconv.FormatInt(id, 10))
	} else {
		f.toggles = append(f.toggles, "enable:"+strconv.FormatInt(id, 10))
	}
	return nil
}
func (f *fakeStaff) SetStaffRole(_ context.Context, _ manage.Actor, id int64, role, notify string) error {
	if f.roleErr != nil {
		return f.roleErr
	}
	f.roles = append(f.roles, role+":"+strconv.FormatInt(id, 10)+":"+notify)
	return nil
}

// isPreMFA — маршруты админки до второго фактора (без проверки роли): вход по коду и ключу, регистрация по коду.
func isPreMFA(key string) bool {
	for _, p := range []string{" /admin/totp", " /admin/passkey/", " /admin/enroll"} {
		if strings.Contains(key, p) {
			return true
		}
	}
	return strings.HasSuffix(key, " /admin/passkey")
}

func fullAdminDeps(d *Deps) {
	d.AdminViewers = newFakeViewers()
	d.Viewers = newFakeViewers()
	d.AdminFeedback = newFakeFeedback()
	d.Passkeys = &fakePasskeys{}
	d.Enroll = &fakeEnroll{}
	d.AdminStaff = &fakeStaff{}
	if f, err := flags.Load("../../config/flags.yaml"); err == nil {
		d.Flags = f
		if f.Enabled("episode_notifications") {
			d.Follows = &fakeFollows{}
		}
	}
	d.Articles = newFakeArticles()
	d.AdminArticles = newFakeAdminArticles()
	d.Moderation = &fakeModerator{}
	d.Comments = &fakeEpisodeComments{}
	d.ViewStats = fakeViewStats{}
}

// TestAdminRouteCapsComplete — у каждого маршрута админки с повышенной сессией есть явное право,
// и каждая строка таблицы — настоящий маршрут (иначе новый маршрут молча стал бы «только Admin»).
func TestAdminRouteCapsComplete(t *testing.T) {
	reg := map[string]bool{}
	for _, r := range New(func() Deps {
		d := deps()
		d.Admin = &fakeAdmin{sessions: map[string]bool{}}
		d.AdminCatalog = newFakeAdminCatalog()
		d.AdminMedia = newFakeAdminMedia()
		d.AdminRights = &fakeAdminRights{}
		fullAdminDeps(&d)
		d.Avatars = mustOpen(t, t.TempDir()) // очередь аватаров (ADR 0076) регистрируется при каталоге аватаров
		return d
	}()).Router().Routes() {
		key := r.Method + " " + r.Path
		if !strings.HasPrefix(r.Path, "/admin") || isPreMFA(key) {
			continue
		}
		reg[key] = true
		if _, ok := adminRouteCaps[key]; !ok {
			t.Errorf("%s: нет права в adminRouteCaps", key)
		}
	}
	for key := range adminRouteCaps {
		if !reg[key] {
			t.Errorf("%s: в adminRouteCaps, но не зарегистрирован", key)
		}
	}
}

// TestModeratorRouteMatrix — отрицательные проверки по каждому маршруту: модератору — 403 на всё, кроме
// CapContent и CapModeration (ADR 0036); Admin — ни одного 403 из-за роли; неизвестная роль — 403 везде.
func TestModeratorRouteMatrix(t *testing.T) {
	for _, role := range []string{auth.RoleModerator, auth.RoleAdmin, "intern"} {
		c, fa := newAdminClientWith(t, false, func(d *Deps) {
			fullAdminDeps(d)
			d.Avatars = mustOpen(t, t.TempDir())
			if fp, ok := d.Passkeys.(*fakePasskeys); ok {
				fp.has = true
			}
		})
		fa.hasTOTP, fa.role = true, role
		// Токен формы берётся до входа (страница /login), cookie CSRF остаётся.
		csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/login", nil)).Body.String())
		c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
		for key, cp := range adminRouteCaps {
			method, path, _ := strings.Cut(key, " ")
			path = strings.NewReplacer(":rid", "2", ":id", "1").Replace(path)
			var rec *httptest.ResponseRecorder
			if method == http.MethodGet {
				rec = c.do(httptest.NewRequest(http.MethodGet, path, nil))
			} else {
				// credential=good — при включённом admin_action_passkey_confirm админ проходит шаг-up (не 403 роли).
				rec = c.post(path, url.Values{"_csrf": {csrf}, "code": {"654321"}, "state": {"pending"}, "credential": {"good"}}, nil)
			}
			// Ожидание задано явно, не через auth.Can: решение владельца O1 (п. 5) и 14 ноября 2026 (ADR 0036).
			want403 := role == "intern" || (role == auth.RoleModerator && cp != auth.CapContent && cp != auth.CapModeration)
			if (rec.Code == http.StatusForbidden) != want403 {
				t.Errorf("%s %s (%s): %d", role, key, cp, rec.Code)
			}
			if _, ok := fa.sessions[c.cookies["hp_admin"].Value]; !ok {
				t.Fatalf("%s %s: сессия потеряна", role, key)
			}
		}
	}
}

// TestModeratorRightsApproveState — запись прав сразу «подтверждено» — подтверждение: модератору 403
// до проверки кода; форма без состояния «подтверждено».
func TestModeratorRightsApproveState(t *testing.T) {
	c, fa := newAdminClientWith(t, false, fullAdminDeps)
	fa.hasTOTP, fa.role = true, auth.RoleModerator
	csrf := csrfFrom(t, c.do(httptest.NewRequest(http.MethodGet, "/login", nil)).Body.String())
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	page := c.do(httptest.NewRequest(http.MethodGet, "/admin/anime/1/rights", nil))
	if page.Code == http.StatusOK && strings.Contains(page.Body.String(), `value="approved"`) {
		t.Fatal("модератору предложено состояние «подтверждено»")
	}
	rec := c.post("/admin/anime/1/rights", url.Values{"_csrf": {csrf}, "code": {"000000"}, "state": {"approved"}}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("approved: %d", rec.Code)
	}
	if _, ok := fa.sessions[c.cookies["hp_admin"].Value]; !ok {
		t.Fatal("код проверен до отказа по роли (000000 отзывает сессию)")
	}
}

func TestRouteCapDefaultAdminOnly(t *testing.T) {
	e := New(deps())
	ctx := e.NewContext(httptest.NewRequest(http.MethodPost, "/admin/new-thing", nil), httptest.NewRecorder())
	ctx.SetPath("/admin/new-thing")
	if cp := routeCap(ctx); cp != auth.CapStaff || auth.Can(auth.RoleModerator, cp) {
		t.Fatalf("маршрут без записи: %s", cp)
	}
}

// TestEnrollRoutes — /admin/enroll*: CSRF, лимит (429), cookie кода, код не открывает админку, нет без Enroll.
func TestEnrollRoutes(t *testing.T) {
	if c, _ := newAdminClient(t, true); c.do(httptest.NewRequest(http.MethodGet, "/admin/enroll", nil)).Code != http.StatusNotFound {
		t.Fatal("/admin/enroll без Enroll")
	}
	fe := &fakeEnroll{}
	c, _ := newAdminClientWith(t, true, func(d *Deps) { d.Passkeys = &fakePasskeys{}; d.Enroll = fe })
	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/enroll", nil))
	if g.Code != http.StatusOK || g.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("форма: %d", g.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/admin/enroll", url.Values{"code": {fakeEnrollCode}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/admin/enroll", url.Values{"_csrf": {csrf}, "code": {fakeEnrollCode}}, map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Fatalf("чужой сайт: %d", r.Code)
	}
	if r := c.post("/admin/enroll", url.Values{"_csrf": {csrf}, "code": {"AAAA"}}, nil); r.Code != http.StatusUnauthorized || c.cookies[enrollCookie] != nil {
		t.Fatalf("неверный код: %d", r.Code)
	}
	r := c.post("/admin/enroll", url.Values{"_csrf": {csrf}, "code": {strings.ToLower(fakeEnrollCode[:4]) + "-" + fakeEnrollCode[4:]}}, nil)
	ck := c.cookies[enrollCookie]
	if r.Code != http.StatusSeeOther || ck == nil || !ck.HttpOnly || !ck.Secure || ck.Path != "/admin/enroll" || ck.SameSite != http.SameSiteStrictMode || ck.Value != fakeEnrollCode {
		t.Fatalf("код: %d %+v", r.Code, ck)
	}
	if strings.Contains(r.Header().Get("Location"), fakeEnrollCode) {
		t.Fatal("код в URL")
	}
	if r := c.do(httptest.NewRequest(http.MethodGet, "/admin", nil)); r.Header().Get("Location") != "/login" {
		t.Fatalf("код открыл админку: %d", r.Code)
	}
	kp := c.do(httptest.NewRequest(http.MethodGet, "/admin/enroll/key", nil))
	if kp.Code != http.StatusOK || !strings.Contains(kp.Body.String(), "mod1") || strings.Contains(kp.Body.String(), fakeEnrollCode) {
		t.Fatalf("страница ключа: %d", kp.Code)
	}
	csrf = csrfFrom(t, kp.Body.String())
	if r := c.post("/admin/enroll/options", url.Values{"_csrf": {csrf}}, nil); r.Code != http.StatusOK || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("параметры: %d", r.Code)
	}
	if r := c.post("/admin/enroll/key", url.Values{"_csrf": {csrf}, "name": {"K"}, "credential": {"bad"}}, nil); r.Header().Get("Location") != "/admin/enroll/key?e=passkey" {
		t.Fatalf("плохой ответ: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/enroll/key", url.Values{"_csrf": {csrf}, "name": {"K"}, "credential": {"good"}}, nil); r.Code != http.StatusOK || c.cookies[enrollCookie] != nil || fe.done != 1 {
		t.Fatalf("регистрация: %d", r.Code)
	}
	// Лимит: 429 и Retry-After на всех запросах, кроме формы.
	fe.throttle = true
	if r := c.post("/admin/enroll", url.Values{"_csrf": {csrf}, "code": {fakeEnrollCode}}, nil); r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" {
		t.Fatalf("лимит: %d", r.Code)
	}
	if r := c.post("/admin/enroll/options", url.Values{"_csrf": {csrf}}, nil); r.Code != http.StatusTooManyRequests {
		t.Fatalf("лимит параметров: %d", r.Code)
	}
}

// TestStaffPage — /admin/staff: только Admin, с повторным кодом, пароль показывается один раз, no-store.
func TestStaffPage(t *testing.T) {
	fs := &fakeStaff{}
	c, fa := newAdminClientWith(t, false, func(d *Deps) { d.AdminStaff = fs })
	fa.hasTOTP = true
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/staff", nil))
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), `href="/admin/staff"`) {
		t.Fatalf("страница: %d", g.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/admin/staff", url.Values{"_csrf": {csrf}, "username": {"mod1"}, "code": {"111111"}}, nil); r.Header().Get("Location") != "/admin/staff?e=code" || len(fs.created) != 0 {
		t.Fatalf("неверный код: %d %v", r.Code, fs.created)
	}
	r := c.post("/admin/staff", url.Values{"_csrf": {csrf}, "username": {"mod1"}, "code": {"654321"}}, nil)
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "pw-xxx") || r.Header().Get("Cache-Control") != "no-store" || len(fs.created) != 1 {
		t.Fatalf("создание: %d", r.Code)
	}
}
