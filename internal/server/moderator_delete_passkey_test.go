package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/db"
)

// Н6 (аудит 2026-11-23, ADR 0069): модератор удаляет тайтл и эпизод только с ключом доступа.
func modDeleteClient(t *testing.T, role string, flagOn, hasKey bool) (*adminClient, string) {
	t.Helper()
	fp := &fakePasskeys{has: hasKey}
	c, fa := newAdminClientWith(t, false, func(d *Deps) {
		fullAdminDeps(d)
		d.Flags = actionPasskeyFlags(flagOn)
		d.Passkeys = fp
	})
	fp.fa = fa
	fa.hasTOTP = true
	fa.role = role
	c.cookies["hp_admin"] = &http.Cookie{Name: "hp_admin", Value: fa.newTok(true)}
	c.cat.anime[1] = &db.AdminGetAnimeRow{ID: 1, Slug: "test-anime", Title: "Тест", Status: db.ContentStatusDraft}
	c.cat.anime[2] = &db.AdminGetAnimeRow{ID: 2, Slug: "test-anime-2", Title: "Тест 2", Status: db.ContentStatusDraft}
	c.cat.eps[10] = &db.AdminGetEpisodeRow{ID: 10, AnimeID: 1, AnimeTitle: "Тест", Number: 1, Status: db.ContentStatusDraft}
	g := c.do(httptest.NewRequest(http.MethodGet, "/admin/anime/1", nil))
	if g.Code != 200 {
		t.Fatalf("карточка тайтла: %d", g.Code)
	}
	return c, csrfFrom(t, g.Body.String())
}

func deleteFormOf(body, action string) string {
	i := strings.Index(body, `action="`+action+`"`)
	if i < 0 {
		return ""
	}
	j := strings.Index(body[i:], "</form>")
	return body[i : i+j]
}

func TestModeratorDeleteNeedsPasskey(t *testing.T) {
	c, csrf := modDeleteClient(t, auth.RoleModerator, true, true)
	page := c.get("/admin/anime/1").Body.String()
	f := deleteFormOf(page, "/admin/anime/1/delete")
	if f == "" || strings.Contains(f, `name="code"`) || !strings.Contains(f, `name="credential"`) || !strings.Contains(page, "/static/passkey.js") {
		t.Fatalf("форма удаления модератора должна быть с ключом, без кода:\n%s", f)
	}
	if !strings.Contains(page, `data-action="anime.delete"`) || !strings.Contains(page, `data-target-type="anime"`) {
		t.Fatal("нет привязки формы к действию anime.delete")
	}
	// Код вместо ключа — отказ, тайтл на месте (запасного варианта нет).
	r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {csrf}, "code": {"654321"}}, nil)
	if c.cat.anime[1] == nil || r.Header().Get("Location") != "/admin/anime/1?e=passkey" {
		t.Fatalf("код вместо ключа: %d %s", r.Code, r.Header().Get("Location"))
	}
	// Модератор получает параметры только для удаления.
	opt := c.post("/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {"anime.delete"}, "target_type": {"anime"}, "target_id": {"1"}, "params": {"{}"}}, nil)
	if opt.Code != 200 || !strings.Contains(opt.Body.String(), "publicKey") {
		t.Fatalf("options anime.delete: %d %s", opt.Code, opt.Body.String())
	}
	for _, a := range [][2]string{{"staff.disable", "admin_user"}, {"viewer.disable", "viewer_user"}, {"staff.grant_admin", "admin_user"}} {
		if r := c.post("/admin/action-passkey/options", url.Values{"_csrf": {csrf}, "action": {a[0]}, "target_type": {a[1]}, "target_id": {"2"}, "params": {"{}"}}, nil); r.Code != http.StatusForbidden {
			t.Fatalf("модератор получил options для %s: %d", a[0], r.Code)
		}
	}
	// С ключом — удаление проходит.
	if r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {csrf}, "credential": {"good"}}, nil); c.cat.anime[1] != nil || r.Header().Get("Location") != "/admin?ok=deleted" {
		t.Fatalf("удаление с ключом: %d %s", r.Code, r.Header().Get("Location"))
	}
}

func TestModeratorDeleteEpisodeAndThrottle(t *testing.T) {
	c, csrf := modDeleteClient(t, auth.RoleModerator, true, true)
	ep := c.get("/admin/episodes/10").Body.String()
	if f := deleteFormOf(ep, "/admin/episodes/10/delete"); f == "" || strings.Contains(f, `name="code"`) || !strings.Contains(f, `data-action="episode.delete"`) {
		t.Fatalf("форма удаления эпизода:\n%s", f)
	}
	r := c.post("/admin/episodes/10/delete", url.Values{"_csrf": {csrf}, "credential": {"throttle"}}, nil)
	if c.cat.eps[10] == nil || r.Header().Get("Retry-After") != "900" || r.Header().Get("Location") != "/admin/episodes/10?e=passkey_throttle" {
		t.Fatalf("throttle: %d %v", r.Code, r.Header())
	}
	if g := c.get("/admin"); g.Header().Get("Location") == "/login" {
		t.Fatal("превышение лимита ключа не должно снимать сессию")
	}
	if r := c.post("/admin/episodes/10/delete", url.Values{"_csrf": {csrf}, "credential": {"good"}}, nil); c.cat.eps[10] != nil || r.Header().Get("Location") != "/admin/anime/1?ok=deleted" {
		t.Fatalf("удаление эпизода: %d %s", r.Code, r.Header().Get("Location"))
	}
}

func TestModeratorDeleteNoPasskey(t *testing.T) {
	c, csrf := modDeleteClient(t, auth.RoleModerator, true, false)
	r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {csrf}, "credential": {"good"}}, nil)
	if c.cat.anime[1] == nil || r.Header().Get("Location") != "/admin/anime/1?e=no_passkey" {
		t.Fatalf("без ключа: %d %s", r.Code, r.Header().Get("Location"))
	}
	page := c.get("/admin/anime/1?e=no_passkey").Body.String()
	if !strings.Contains(page, actionNoPasskeyMsg) || !strings.Contains(page, `href="/admin/passkeys"`) {
		t.Fatal("нет сообщения «добавьте ключ» со ссылкой на /admin/passkeys")
	}
}

// Admin удаляет, как раньше, повторным кодом; флаг выключен — модератор тоже по коду.
func TestDeleteAdminKeepsCodeAndFlagOff(t *testing.T) {
	c, csrf := modDeleteClient(t, auth.RoleAdmin, true, true)
	if f := deleteFormOf(c.get("/admin/anime/1").Body.String(), "/admin/anime/1/delete"); !strings.Contains(f, `name="code"`) || strings.Contains(f, "data-action-passkey") {
		t.Fatalf("у Admin форма удаления должна остаться с кодом:\n%s", f)
	}
	if r := c.post("/admin/anime/1/delete", url.Values{"_csrf": {csrf}, "code": {"654321"}}, nil); c.cat.anime[1] != nil || r.Header().Get("Location") != "/admin?ok=deleted" {
		t.Fatalf("Admin по коду: %d %s", r.Code, r.Header().Get("Location"))
	}

	m, mcsrf := modDeleteClient(t, auth.RoleModerator, false, true)
	if f := deleteFormOf(m.get("/admin/anime/1").Body.String(), "/admin/anime/1/delete"); !strings.Contains(f, `name="code"`) {
		t.Fatal("флаг выключен — у модератора форма с кодом")
	}
	if r := m.post("/admin/anime/1/delete", url.Values{"_csrf": {mcsrf}, "code": {"654321"}}, nil); m.cat.anime[1] != nil || r.Code != http.StatusSeeOther {
		t.Fatalf("флаг выключен, модератор по коду: %d %s", r.Code, r.Header().Get("Location"))
	}
}
