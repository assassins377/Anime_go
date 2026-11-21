package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/viewstats"
)

type fakeViewStats struct {
	err error
}

func (f fakeViewStats) Site(_ context.Context, days int) (viewstats.Series, error) {
	if f.err != nil {
		return viewstats.Series{}, f.err
	}
	today := viewstats.TodayUTC()
	return viewstats.Fill(today, days, []viewstats.Point{
		{Day: today, Views: 4},
		{Day: today.AddDate(0, 0, -1), Views: 2},
	}), nil
}

func (f fakeViewStats) Anime(_ context.Context, animeID int64, days int) (viewstats.Series, error) {
	if f.err != nil {
		return viewstats.Series{}, f.err
	}
	today := viewstats.TodayUTC()
	var rows []viewstats.Point
	if animeID == 1 {
		rows = []viewstats.Point{{Day: today, Views: 9}}
	}
	return viewstats.Fill(today, days, rows), nil
}

var viewStatsFlags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"view_stats": {Level: "L3", Default: true}}}

func statsAdmin(t *testing.T) (*adminClient, *fakeAdmin, *fakeAdminCatalog) {
	t.Helper()
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Flags = viewStatsFlags
		d.ViewStats = fakeViewStats{}
	})
	fa.hasTOTP = true
	c.login("owner", "correct horse battery", nil)
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	if r := c.post("/admin/totp", map[string][]string{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
	return c, fa, c.catalog()
}

func TestAdminStatsFlagOff(t *testing.T) {
	c, _, _ := adminIn(t)
	if r := c.get("/admin/stats"); r.Code != http.StatusNotFound {
		t.Fatalf("без флага: %d", r.Code)
	}
	b := c.get("/admin").Body.String()
	if strings.Contains(b, `href="/admin/stats"`) || strings.Contains(b, "Статистика") {
		t.Fatal("пункт меню при выключенном флаге")
	}
}

func TestAdminStatsRequiresMFA(t *testing.T) {
	c, _ := newAdminClientWith(t, true, func(d *Deps) {
		d.Flags = viewStatsFlags
		d.ViewStats = fakeViewStats{}
	})
	r := c.get("/admin/stats")
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("без сессии: %d %s", r.Code, r.Header().Get("Location"))
	}
}

func TestAdminStatsPage(t *testing.T) {
	c, _, _ := statsAdmin(t)
	r := c.get("/admin/stats")
	b := r.Body.String()
	if r.Code != 200 {
		t.Fatalf("code %d", r.Code)
	}
	for _, w := range []string{"Статистика просмотров", "7 дней", "30 дней", "90 дней", `aria-current="page">30 дней`,
		"За 30 дн.:", "<svg", "admin-chart", `href="/admin/stats.csv?days=30"`, "Скачать CSV", "По дням"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, "style=") || strings.Contains(b, "<script") || strings.Contains(b, "http://") && strings.Contains(b, "<script src") {
		t.Error("inline style или сторонний скрипт")
	}
	if strings.Contains(b, "style=") {
		t.Error("style=")
	}
	if r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control: %s", r.Header().Get("Cache-Control"))
	}
	r7 := c.get("/admin/stats?days=7")
	if r7.Code != 200 || !strings.Contains(r7.Body.String(), `aria-current="page">7 дней`) {
		t.Fatalf("7 дней: %d", r7.Code)
	}
	if r := c.get("/admin/stats?days=15"); r.Code != http.StatusBadRequest {
		t.Fatalf("неверный период: %d", r.Code)
	}
}

func TestAdminStatsCSV(t *testing.T) {
	c, _, _ := statsAdmin(t)
	r := c.get("/admin/stats.csv?days=7")
	if r.Code != 200 {
		t.Fatalf("code %d", r.Code)
	}
	if ct := r.Header().Get("Content-Type"); !strings.Contains(ct, "text/csv") {
		t.Fatalf("Content-Type %s", ct)
	}
	if d := r.Header().Get("Content-Disposition"); !strings.Contains(d, "views-site-7d.csv") {
		t.Fatalf("Disposition %s", d)
	}
	body := r.Body.Bytes()
	if len(body) < 3 || body[0] != 0xEF {
		t.Fatal("нет BOM")
	}
	s := string(body)
	if !strings.Contains(s, "дата") || !strings.Contains(s, "просмотры") {
		t.Fatalf("%s", s)
	}
	if r := c.get("/admin/stats.csv?days=12"); r.Code != http.StatusBadRequest {
		t.Fatalf("плохой days: %d", r.Code)
	}
}

func TestAdminAnimeViewsAndCSV(t *testing.T) {
	c, _, cat := statsAdmin(t)
	cat.anime[1] = &db.AdminGetAnimeRow{ID: 1, Slug: "orbit", Title: "=CMD|x"}
	r := c.get("/admin/anime/1?days=7")
	b := r.Body.String()
	if r.Code != 200 {
		t.Fatalf("карточка: %d", r.Code)
	}
	for _, w := range []string{`id="views"`, "Просмотры", `href="/admin/anime/1/stats.csv?days=7"`, "За 7 дн.:", "<svg", "admin-chart"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	if strings.Contains(b, "style=") {
		t.Error("style= на карточке")
	}
	csv := c.get("/admin/anime/1/stats.csv?days=7")
	if csv.Code != 200 || !strings.Contains(csv.Header().Get("Content-Disposition"), "views-orbit-7d.csv") {
		t.Fatalf("csv: %d %s", csv.Code, csv.Header().Get("Content-Disposition"))
	}
	if !strings.Contains(csv.Body.String(), "'=CMD") {
		t.Fatalf("формула не экранирована: %s", csv.Body.String())
	}
	if r := c.get("/admin/anime/9/stats.csv"); r.Code != http.StatusNotFound {
		t.Fatalf("нет тайтла: %d", r.Code)
	}
	if r := c.get("/admin/anime/1?days=11"); r.Code != http.StatusBadRequest {
		t.Fatalf("плохой days на карточке: %d", r.Code)
	}
}

func TestAdminStatsModeratorOK(t *testing.T) {
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.Flags = viewStatsFlags
		d.ViewStats = fakeViewStats{}
	})
	fa.hasTOTP, fa.role = true, auth.RoleModerator
	c.login("owner", "correct horse battery", nil)
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	if r := c.post("/admin/totp", map[string][]string{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
	r := c.get("/admin/stats?days=90")
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Статистика просмотров") {
		t.Fatalf("модератор: %d", r.Code)
	}
}

func TestAdminAnimeViewsHiddenWhenFlagOff(t *testing.T) {
	c, _, cat := adminIn(t)
	cat.anime[1] = &db.AdminGetAnimeRow{ID: 1, Slug: "orbit", Title: "Орбита"}
	b := c.get("/admin/anime/1").Body.String()
	if strings.Contains(b, `id="views"`) || strings.Contains(b, "Скачать CSV") || strings.Contains(b, `href="/admin/stats"`) {
		t.Fatal("блок статистики при выключенном флаге")
	}
}
