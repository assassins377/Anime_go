package server

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/manage"
)

// fakeAdminRights — записи прав в памяти (ADR 0015).
type fakeAdminRights struct {
	cat  *fakeAdminCatalog
	rows []db.AdminListRightsRow
}

func (f *fakeAdminRights) Rights(_ context.Context, aid int64) ([]db.AdminListRightsRow, error) {
	var out []db.AdminListRightsRow
	for _, r := range f.rows {
		if r.AnimeID == aid {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeAdminRights) CreateRights(_ context.Context, a manage.Actor, aid int64, in manage.RightsInput) (int64, error) {
	if _, ok := f.cat.anime[aid]; !ok {
		return 0, manage.ErrNotFound
	}
	if in.Holder == "" {
		return 0, manage.Invalid{"holder": "Правообладатель или лицензиар: от 1 до 256 символов."}
	}
	id := int64(len(f.rows) + 1)
	f.rows = append(f.rows, db.AdminListRightsRow{ID: id, AnimeID: aid, Basis: in.Basis, Holder: in.Holder, ContractRef: in.ContractRef,
		Territories: in.Territories, Uses: strings.Join(in.Uses, ","), State: in.State, ValidFrom: pgtype.Date{Valid: true}})
	f.cat.audit(a, "rights.create", id)
	return id, nil
}

func (f *fakeAdminRights) SetRightsState(_ context.Context, a manage.Actor, id int64, t manage.RightsTransition, reason string) (int64, error) {
	if id < 1 || int(id) > len(f.rows) {
		return 0, manage.ErrNotFound
	}
	r := &f.rows[id-1]
	if t != manage.RightsApprove && len(reason) < 3 {
		return r.AnimeID, manage.Invalid{"reason": "x"}
	}
	from := map[manage.RightsTransition]string{manage.RightsApprove: "pending", manage.RightsReject: "pending", manage.RightsRevoke: "approved"}[t]
	if r.State != from {
		return r.AnimeID, manage.ErrNoChange
	}
	r.State = map[manage.RightsTransition]string{manage.RightsApprove: "approved", manage.RightsReject: "rejected", manage.RightsRevoke: "revoked"}[t]
	f.cat.audit(a, "rights."+string(t), id)
	return r.AnimeID, nil
}

func TestAdminRightsFlow(t *testing.T) {
	c, _, cat := adminIn(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	if r := c.post("/admin/anime", url.Values{"_csrf": {tok}, "slug": {"r"}, "title": {"R"}, "kind": {"tv"}, "year": {"2020"}, "age_rating": {"18+"}, "release_status": {"completed"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	if b := c.get("/admin/anime/1").Body.String(); !strings.Contains(b, `href="/admin/anime/1/rights"`) {
		t.Fatal("нет ссылки на права")
	}
	p := c.get("/admin/anime/1/rights")
	if p.Code != 200 || p.Header().Get("Cache-Control") != "no-store" || !strings.Contains(p.Body.String(), "Записей нет") {
		t.Fatalf("страница прав: %d", p.Code)
	}
	if r := c.get("/admin/anime/99/rights"); r.Code != http.StatusNotFound {
		t.Fatalf("чужой/несуществующий тайтл: %d", r.Code)
	}
	form := url.Values{"_csrf": {tok}, "basis": {"own"}, "holder": {"Владелец"}, "contract_ref": {"исходники"}, "territories": {"WW"},
		"uses": {"stream"}, "valid_from": {"2020-01-01"}, "state": {"pending"}}
	// Без CSRF — 403.
	noCSRF := url.Values{}
	for k, v := range form {
		if k != "_csrf" {
			noCSRF[k] = v
		}
	}
	if r := c.post("/admin/anime/1/rights", noCSRF, nil); r.Code != http.StatusForbidden || len(c.rights.rows) != 0 {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	bad := url.Values{}
	for k, v := range form {
		bad[k] = v
	}
	bad.Set("holder", "")
	if r := c.post("/admin/anime/1/rights", bad, nil); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), `value="исходники"`) {
		t.Fatalf("валидация: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/rights", form, nil); r.Header().Get("Location") != "/admin/anime/1/rights?ok=rights_created" {
		t.Fatalf("создание: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/rights/1/approve", url.Values{"_csrf": {tok}, "anime": {"1"}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/anime/1/rights?ok=rights_approve" {
		t.Fatalf("подтверждение: %s", r.Header().Get("Location"))
	}
	// Отзыв — только с верным кодом и причиной.
	for _, code := range []string{"", "111111"} {
		r := c.post("/admin/rights/1/revoke", url.Values{"_csrf": {tok}, "anime": {"1"}, "reason": {"жалоба"}, "code": {code}}, nil)
		if r.Header().Get("Location") != "/admin/anime/1/rights?e=code" || c.rights.rows[0].State != "approved" {
			t.Fatalf("отзыв без кода %q: %s", code, r.Header().Get("Location"))
		}
	}
	// Подменённое поле anime влияет только на адрес возврата (число), не на объект.
	if r := c.post("/admin/rights/1/revoke", url.Values{"_csrf": {tok}, "anime": {"/evil"}, "reason": {"жалоба"}, "code": {"1"}}, nil); r.Header().Get("Location") != "/admin?e=code" {
		t.Fatalf("возврат при подмене: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/rights/1/revoke", url.Values{"_csrf": {tok}, "anime": {"1"}, "reason": {""}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/anime/1/rights?e=rights_reason" {
		t.Fatalf("отзыв без причины: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/rights/1/revoke", url.Values{"_csrf": {tok}, "anime": {"1"}, "reason": {"жалоба правообладателя"}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/anime/1/rights?ok=rights_revoke" || c.rights.rows[0].State != "revoked" {
		t.Fatalf("отзыв: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/rights/99/approve", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("несуществующая запись: %d", r.Code)
	}
	got := strings.Join(cat.log, "\n")
	for _, w := range []string{"rights.create", "rights.approve", "rights.revoke"} {
		if !strings.Contains(got, "owner "+w+" ") {
			t.Errorf("в журнале нет %s", w)
		}
	}
}

// Без второго фактора раздел прав недоступен.
func TestAdminRightsRequiresMFA(t *testing.T) {
	c, _ := newAdminClient(t, true)
	for _, p := range []string{"/admin/anime/1/rights"} {
		if r := c.get(p); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
			t.Errorf("%s без сессии: %d", p, r.Code)
		}
	}
	if r := c.post("/admin/rights/1/approve", url.Values{}, nil); r.Code != http.StatusForbidden && r.Code != http.StatusSeeOther {
		t.Errorf("POST без сессии: %d", r.Code)
	}
	if c.rights.rows != nil {
		t.Fatal("изменено без сессии")
	}
}

// Публикация эпизода без прав — сообщение, статус не меняется.
func TestEpisodePublishNoRights(t *testing.T) {
	c, _, cat := adminIn(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	cat.anime[1] = &db.AdminGetAnimeRow{ID: 1, Slug: "x", Title: "X"}
	cat.eps[5] = &db.AdminGetEpisodeRow{ID: 5, AnimeID: 1, Number: 1}
	cat.noRights = true
	r := c.post("/admin/episodes/5/publish", url.Values{"_csrf": {tok}}, nil)
	if r.Header().Get("Location") != "/admin/episodes/5?e=norights" || cat.eps[5].Status == db.ContentStatusPublished {
		t.Fatalf("без прав: %s", r.Header().Get("Location"))
	}
	if !strings.Contains(c.get("/admin/episodes/5?e=norights").Body.String(), "Права на материал") {
		t.Fatal("нет сообщения")
	}
}
