package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"goanime/internal/db"
)

// Выключатель публикации (ADR 0020): публикация тайтла и эпизода — отказ без изменений и записи в журнал;
// снятие и удаление работают; HTTP-обход (прямой POST) упирается в тот же use case.
func TestPublicationKillSwitch(t *testing.T) {
	c, _, cat := adminIn(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	cat.publishOff = true
	cat.anime[1] = &db.AdminGetAnimeRow{ID: 1, Slug: "x", Title: "X", Status: db.ContentStatusDraft}
	cat.anime[2] = &db.AdminGetAnimeRow{ID: 2, Slug: "y", Title: "Y", Status: db.ContentStatusPublished}
	cat.eps[5] = &db.AdminGetEpisodeRow{ID: 5, AnimeID: 2, Number: 1, Status: db.ContentStatusDraft}
	cat.eps[6] = &db.AdminGetEpisodeRow{ID: 6, AnimeID: 2, Number: 2, Status: db.ContentStatusPublished}
	logBefore := len(cat.log)

	if r := c.post("/admin/anime/1/publish", url.Values{"_csrf": {tok}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=publish_off" || cat.anime[1].Status != db.ContentStatusDraft {
		t.Fatalf("тайтл: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/episodes/5/publish", url.Values{"_csrf": {tok}}, nil); r.Header().Get("Location") != "/admin/episodes/5?e=publish_off" || cat.eps[5].Status != db.ContentStatusDraft {
		t.Fatalf("эпизод: %d %s", r.Code, r.Header().Get("Location"))
	}
	if len(cat.log) != logBefore {
		t.Fatalf("журнал при отказе: %v", cat.log[logBefore:])
	}
	if b := c.get("/admin/episodes/5?e=publish_off").Body.String(); !strings.Contains(b, "APP_PUBLICATION=false") {
		t.Fatal("нет сообщения о выключателе")
	}
	// Без CSRF прямой POST не доходит даже до выключателя.
	if r := c.post("/admin/anime/1/publish", url.Values{}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	// Снятие (с повторным кодом) и удаление — работают при выключенной публикации.
	if r := c.post("/admin/episodes/6/unpublish", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther || cat.eps[6].Status != db.ContentStatusDraft {
		t.Fatalf("снятие эпизода: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/anime/2/unpublish", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther || cat.anime[2].Status != db.ContentStatusDraft {
		t.Fatalf("снятие тайтла: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/episodes/5/delete", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("удаление: %d", r.Code)
	}
	// Выключатель снят — публикация снова работает.
	cat.publishOff = false
	if r := c.post("/admin/anime/1/publish", url.Values{"_csrf": {tok}}, nil); r.Header().Get("Location") != "/admin/anime/1?ok=published" {
		t.Fatalf("после снятия выключателя: %s", r.Header().Get("Location"))
	}
}
