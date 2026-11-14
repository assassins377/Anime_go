package migtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/auth"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/server"
	"goanime/internal/viewer"
)

// browser — клиент с собственными cookie (у каждого зрителя свой «браузер»).
type browser struct {
	t       *testing.T
	h       http.Handler
	cookies map[string]*http.Cookie
}

func (b *browser) do(method, path string, form url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	var r *http.Request
	if form != nil {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	} else {
		r = httptest.NewRequest(method, path, nil)
	}
	server.Adult(r)
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c
		}
	}
	return w
}

var csrfRe = regexp.MustCompile(`name="_csrf" value="([^"]+)"`)

func (b *browser) csrf(path string) string {
	b.t.Helper()
	m := csrfRe.FindStringSubmatch(b.do(http.MethodGet, path, nil).Body.String())
	if m == nil {
		b.t.Fatalf("нет CSRF на %s", path)
	}
	return m[1]
}

// TestIDORRealStack — IDOR-проверки L2 на настоящем стеке (server.New + сервисы + БД под goanime_app):
// зритель не читает и не меняет чужие данные, не попадает в админку, его токен не принимается
// как административный; HLS выдаётся только по действующей сессии, опубликованному эпизоду и действующим
// правам на каждый запрос, а отзыв сессии одного зрителя не затрагивает другого.
func TestIDORRealStack(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	pool := func(role string) *pgxpool.Pool {
		x := u
		if role != "" {
			x = asRole(t, u, role)
		}
		p, err := pgxpool.New(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	owner, mig, app := pool(""), pool(migratorRole), pool(appRole)
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := auth.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &capture{}
	vs := viewer.Service{DB: app, Mail: mailer, BaseURL: "http://example.com", SyncMail: true}
	ms := manage.Service{DB: app}
	authSvc := auth.Service{Q: db.New(app), Box: box}

	// Опубликованный эпизод с готовым HLS (как после media-worker) и черновик с HLS.
	hlsDir := t.TempDir()
	var ep, draft, aid int64
	if err := owner.QueryRow(ctx, `SELECT e.id, e.anime_id FROM episodes e JOIN anime a ON a.id = e.anime_id
		WHERE e.status = 'published' AND a.status = 'published' ORDER BY e.id LIMIT 1`).Scan(&ep, &aid); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL
		WHERE id = (SELECT id FROM episodes WHERE id <> $1 AND anime_id = $2 ORDER BY id LIMIT 1) RETURNING id`, ep, aid).Scan(&draft); err != nil {
		t.Fatal(err)
	}
	for i, e := range []int64{ep, draft} {
		k := strings.Repeat(string("ab"[i]), 32)
		if err := os.MkdirAll(filepath.Join(hlsDir, k), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hlsDir, k, "master.m3u8"), []byte("#EXTM3U\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Exec(ctx, `INSERT INTO media_sources (episode_id, storage_key, size_bytes, container, hls_key, hls_profiles, hls_bytes, hls_at)
			VALUES ($1, $2, 1048576, 'mp4', $3, '480p', 8, now())`, e, strings.Repeat(string("cd"[i]), 32), k); err != nil {
			t.Fatal(err)
		}
	}
	root, err := server.OpenHLS(hlsDir)
	if err != nil {
		t.Fatal(err)
	}
	h := server.New(server.Deps{DB: app, Pages: catalog.Service{Q: db.New(app)}, Admin: authSvc, AdminCatalog: manage.Service{DB: app}, AdminRights: ms, AdminMedia: ms,
		Viewers: vs, AdminViewers: vs, Playback: ms, HLS: root, BaseURL: "http://example.com"})

	// Два зрителя по приглашениям, каждый входит в своём «браузере».
	ids := map[string]int64{}
	users := map[string]*browser{}
	for _, email := range []string{"a@example.com", "b@example.com"} {
		if _, err := vs.CreateInvite(ctx, viewer.Actor{Name: "owner"}, email); err != nil {
			t.Fatal(err)
		}
		if _, err := vs.Register(ctx, mailer.last(t, "invite"), "password of "+email, "192.0.2.1"); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := owner.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email = $1`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[email] = id
		b := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
		tok := b.csrf("/account/login")
		if r := b.do(http.MethodPost, "/account/login", url.Values{"_csrf": {tok}, "email": {email}, "password": {"password of " + email}}); r.Code != http.StatusSeeOther {
			t.Fatalf("вход %s: %d", email, r.Code)
		}
		users[email] = b
	}
	a, b := users["a@example.com"], users["b@example.com"]

	// 1. Аккаунт: каждый видит только себя; параметры запроса не подменяют владельца.
	for _, p := range []string{"/account", fmt.Sprintf("/account?user_id=%d", ids["b@example.com"]), "/account?email=b@example.com"} {
		body := a.do(http.MethodGet, p, nil).Body.String()
		if !strings.Contains(body, "a@example.com") || strings.Contains(body, "b@example.com") {
			t.Fatalf("%s: зритель A видит чужой аккаунт", p)
		}
	}
	// Смена пароля меняет только свой аккаунт, даже если в форме подставлен чужой id/адрес.
	tok := a.csrf("/account")
	if r := a.do(http.MethodPost, "/account/password", url.Values{"_csrf": {tok}, "current": {"password of a@example.com"}, "password": {"new password for a 1"},
		"user_id": {fmt.Sprint(ids["b@example.com"])}, "email": {"b@example.com"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("смена пароля: %d", r.Code)
	}
	if _, err := vs.Login(ctx, "b@example.com", "password of b@example.com", "192.0.2.9"); err != nil {
		t.Fatalf("пароль B изменился: %v", err)
	}
	if _, err := vs.Login(ctx, "a@example.com", "new password for a 1", "192.0.2.9"); err != nil {
		t.Fatalf("пароль A не изменился: %v", err)
	}

	// 2. Админка зрителю закрыта: GET — на /login, POST — отказ; ничего не меняется.
	for _, p := range []string{"/admin", "/admin/viewers", "/admin/audit", "/admin/media", fmt.Sprintf("/admin/anime/%d", aid), fmt.Sprintf("/admin/anime/%d/rights", aid), fmt.Sprintf("/admin/episodes/%d", ep)} {
		if r := a.do(http.MethodGet, p, nil); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
			t.Errorf("зритель открыл %s: %d %s", p, r.Code, r.Header().Get("Location"))
		}
	}
	tok = a.csrf("/account")
	for _, p := range []string{fmt.Sprintf("/admin/viewers/%d/disable", ids["b@example.com"]), fmt.Sprintf("/admin/viewers/%d/sessions/revoke", ids["b@example.com"]),
		fmt.Sprintf("/admin/episodes/%d/unpublish", ep), fmt.Sprintf("/admin/anime/%d/rights", aid), "/admin/viewers/invites"} {
		if r := a.do(http.MethodPost, p, url.Values{"_csrf": {tok}, "email": {"x@example.com"}}); r.Code < 300 || r.Code == http.StatusOK {
			t.Errorf("зритель выполнил POST %s: %d", p, r.Code)
		}
	}
	var n int
	_ = owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action LIKE 'viewer.%' AND action NOT IN ('viewer.invite')`).Scan(&n)
	if n != 0 {
		t.Fatalf("зритель изменил админские объекты: %d записей", n)
	}
	// Токен зрителя не является административной сессией (разные таблицы).
	for _, ck := range a.cookies {
		if _, err := authSvc.Session(ctx, ck.Value); err == nil {
			t.Fatalf("cookie зрителя %s принята как сессия администратора", ck.Name)
		}
	}

	// 3. HLS: гость — 403; без прав — 404; с правами — 200 (GET и HEAD); черновик и чужие id — 404.
	hls := fmt.Sprintf("/media/hls/%d/master.m3u8", ep)
	guest := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
	if r := guest.do(http.MethodGet, hls, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость: %d", r.Code)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != http.StatusNotFound {
		t.Fatalf("без прав: %d", r.Code)
	}
	rid, err := ms.CreateRights(ctx, manage.Actor{ID: 1, Name: "owner"}, aid, manage.RightsInput{Basis: "own", Holder: "Владелец",
		ContractRef: "исходники", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	for _, br := range []*browser{a, b} {
		if r := br.do(http.MethodGet, hls, nil); r.Code != 200 || !strings.Contains(r.Body.String(), "EXTM3U") {
			t.Fatalf("зритель с правами: %d", r.Code)
		}
		if r := br.do(http.MethodHead, hls, nil); r.Code != 200 {
			t.Fatalf("HEAD: %d", r.Code)
		}
	}
	for _, p := range []string{fmt.Sprintf("/media/hls/%d/master.m3u8", draft), "/media/hls/999999/master.m3u8", "/media/hls/" + strings.Repeat("a", 32) + "/master.m3u8"} {
		if r := a.do(http.MethodGet, p, nil); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
	// 3а. Прогресс и история (ADR 0017, ADR 0044): только свои; черновик и чужие id — 404;
	// form без X-HP-Progress (sendBeacon) при своём Origin — 204; иной тип без заголовка — 403.
	save := func(br *browser, epID int64, pos string, hdr bool) int {
		r := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/account/progress/%d", epID), strings.NewReader(url.Values{"pos": {pos}, "dur": {"1440"}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "http://example.com")
		if hdr {
			r.Header.Set("X-HP-Progress", "1")
		}
		server.Adult(r)
		for _, c := range br.cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	plain := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/account/progress/%d", ep), strings.NewReader("pos=300&dur=1440"))
	plain.Header.Set("Content-Type", "text/plain")
	plain.Header.Set("Origin", "http://example.com")
	server.Adult(plain)
	for _, c := range a.cookies {
		plain.AddCookie(c)
	}
	pw := httptest.NewRecorder()
	h.ServeHTTP(pw, plain)
	if pw.Code != http.StatusForbidden {
		t.Fatalf("прогресс без заголовка и не form: %d", pw.Code)
	}
	if c := save(a, ep, "10", false); c != http.StatusNoContent {
		t.Fatalf("прогресс sendBeacon: %d", c)
	}
	if c := save(guest, ep, "300", true); c != http.StatusForbidden {
		t.Fatalf("прогресс гостя: %d", c)
	}
	if c := save(a, draft, "300", true); c != http.StatusNotFound {
		t.Fatalf("прогресс черновика: %d", c)
	}
	if c := save(a, ep, "300", true); c != http.StatusNoContent {
		t.Fatalf("прогресс A: %d", c)
	}
	if c := save(b, ep, "45", true); c != http.StatusNoContent {
		t.Fatalf("прогресс B: %d", c)
	}
	var posA, posB int
	_ = owner.QueryRow(ctx, `SELECT position_sec FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["a@example.com"], ep).Scan(&posA)
	_ = owner.QueryRow(ctx, `SELECT position_sec FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["b@example.com"], ep).Scan(&posB)
	if posA != 300 || posB != 45 {
		t.Fatalf("прогресс смешался: A=%d B=%d", posA, posB)
	}
	epPath := ""
	_ = owner.QueryRow(ctx, `SELECT '/anime/' || a.slug || '/episodes/' || e.number FROM episodes e JOIN anime a ON a.id = e.anime_id WHERE e.id = $1`, ep).Scan(&epPath)
	if body := a.do(http.MethodGet, epPath, nil).Body.String(); !strings.Contains(body, `data-resume="300"`) {
		t.Fatalf("A: нет продолжения с 300 на %s", epPath)
	}
	// Ищем «0:45 ·» / «5:00 ·» (позиция в истории), а не подстроку «5:00»: метка времени UTC
	// в формате 15:04 в 15:00 даёт «15:00» и ложно срабатывала бы как чужой прогресс.
	if body := b.do(http.MethodGet, fmt.Sprintf("/account/history?user_id=%d", ids["a@example.com"]), nil).Body.String(); !strings.Contains(body, "0:45 ·") || strings.Contains(body, "5:00 ·") {
		t.Fatal("B видит историю A")
	}
	// 3b. «Убрать» карточку (ADR 0030): только своя строка; без CSRF — 403; чужой user_id в форме игнорируется.
	if r := a.do(http.MethodPost, fmt.Sprintf("/account/continue/%d", ep), url.Values{}); r.Code != http.StatusForbidden {
		t.Fatalf("убрать без CSRF: %d", r.Code)
	}
	tok = b.csrf("/")
	if r := b.do(http.MethodPost, fmt.Sprintf("/account/continue/%d", ep), url.Values{"_csrf": {tok}, "user_id": {fmt.Sprint(ids["a@example.com"])}}); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" {
		t.Fatalf("убрать B: %d %s", r.Code, r.Header().Get("Location"))
	}
	var hiddenA, hiddenB bool
	if err := owner.QueryRow(ctx, `SELECT continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["a@example.com"], ep).Scan(&hiddenA); err != nil || hiddenA {
		t.Fatalf("убрать B задело A: hidden=%v err=%v", hiddenA, err)
	}
	if err := owner.QueryRow(ctx, `SELECT continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["b@example.com"], ep).Scan(&hiddenB); err != nil || !hiddenB {
		t.Fatalf("убрать B: hidden=%v err=%v", hiddenB, err)
	}
	if !strings.Contains(a.do(http.MethodGet, "/", nil).Body.String(), "Продолжить просмотр") {
		t.Fatal("A потерял блок после убрать B")
	}
	if strings.Contains(b.do(http.MethodGet, "/", nil).Body.String(), "Продолжить просмотр") {
		t.Fatal("B всё ещё видит блок")
	}
	if body := b.do(http.MethodGet, "/account/history", nil).Body.String(); !strings.Contains(body, "0:45 ·") {
		t.Fatal("B потерял историю после убрать")
	}
	tok = a.csrf("/")
	if r := a.do(http.MethodPost, fmt.Sprintf("/account/continue/%d", ep), url.Values{"_csrf": {tok}}); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/" {
		t.Fatalf("убрать A: %d %s", r.Code, r.Header().Get("Location"))
	}
	if err := owner.QueryRow(ctx, `SELECT position_sec, continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["a@example.com"], ep).Scan(&posA, &hiddenA); err != nil || posA != 300 || !hiddenA {
		t.Fatalf("убрать A стёрло прогресс: pos=%d hidden=%v err=%v", posA, hiddenA, err)
	}
	if strings.Contains(a.do(http.MethodGet, "/", nil).Body.String(), "Продолжить просмотр") {
		t.Fatal("карточка A не исчезла")
	}
	if body := a.do(http.MethodGet, epPath, nil).Body.String(); !strings.Contains(body, `data-resume="300"`) {
		t.Fatal("A потерял позицию после убрать")
	}
	if body := a.do(http.MethodGet, "/account/history", nil).Body.String(); !strings.Contains(body, "5:00 ·") {
		t.Fatal("A потерял историю после убрать")
	}
	if c := save(a, ep, "300", true); c != http.StatusNoContent {
		t.Fatalf("вернуть прогресс A: %d", c)
	}
	if err := owner.QueryRow(ctx, `SELECT continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, ids["a@example.com"], ep).Scan(&hiddenA); err != nil || hiddenA {
		t.Fatalf("новое сохранение не вернуло карточку A: hidden=%v err=%v", hiddenA, err)
	}
	if !strings.Contains(a.do(http.MethodGet, "/", nil).Body.String(), "Продолжить просмотр") {
		t.Fatal("карточка A не вернулась после нового прогресса")
	}
	tok = b.csrf("/account/history")
	if r := b.do(http.MethodPost, "/account/history/clear", url.Values{"_csrf": {tok}, "user_id": {fmt.Sprint(ids["a@example.com"])}}); r.Code != http.StatusSeeOther {
		t.Fatalf("очистка B: %d", r.Code)
	}
	var left int
	_ = owner.QueryRow(ctx, `SELECT count(*) FROM viewer_watch_progress WHERE user_id = $1`, ids["a@example.com"]).Scan(&left)
	if left != 1 {
		t.Fatalf("очистка B задела A: %d", left)
	}
	_ = owner.QueryRow(ctx, `SELECT count(*) FROM viewer_watch_progress WHERE user_id = $1`, ids["b@example.com"]).Scan(&left)
	if left != 0 {
		t.Fatalf("очистка B: осталось %d", left)
	}
	// Отзыв сессий B администратором: B — 403 сразу, A — без изменений.
	if _, err := vs.RevokeSessions(ctx, viewer.Actor{Name: "owner"}, ids["b@example.com"]); err != nil {
		t.Fatal(err)
	}
	if r := b.do(http.MethodGet, hls, nil); r.Code != http.StatusForbidden {
		t.Fatalf("B после отзыва: %d", r.Code)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != 200 {
		t.Fatalf("A после отзыва сессий B: %d", r.Code)
	}
	// Блокировка A: 403 на следующем запросе.
	if err := vs.SetDisabled(ctx, viewer.Actor{Name: "owner"}, ids["a@example.com"], true); err != nil {
		t.Fatal(err)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != http.StatusForbidden {
		t.Fatalf("A заблокирован: %d", r.Code)
	}
	_ = vs.SetDisabled(ctx, viewer.Actor{Name: "owner"}, ids["a@example.com"], false)
	// A вошёл снова: доступ есть; отзыв прав — 404 на следующем запросе; снятие эпизода — тоже.
	tok = a.csrf("/account/login")
	if r := a.do(http.MethodPost, "/account/login", url.Values{"_csrf": {tok}, "email": {"a@example.com"}, "password": {"new password for a 1"}}); r.Code != http.StatusSeeOther {
		t.Fatalf("повторный вход: %d", r.Code)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != 200 {
		t.Fatalf("после разблокировки: %d", r.Code)
	}
	if _, err := ms.SetRightsState(ctx, manage.Actor{ID: 1, Name: "owner"}, rid, manage.RightsRevoke, "проверка отзыва"); err != nil {
		t.Fatal(err)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != http.StatusNotFound {
		t.Fatalf("после отзыва прав: %d", r.Code)
	}
	// Выход: следующий запрос — 403.
	tok = a.csrf("/account")
	if r := a.do(http.MethodPost, "/account/logout", url.Values{"_csrf": {tok}}); r.Code != http.StatusSeeOther {
		t.Fatalf("выход: %d", r.Code)
	}
	if r := a.do(http.MethodGet, hls, nil); r.Code != http.StatusForbidden {
		t.Fatalf("после выхода: %d", r.Code)
	}
}
