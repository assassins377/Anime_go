package server

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"goanime/internal/flags"
	"goanime/internal/viewer"
)

var selfServiceFlags = flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{
	"account_self_service": {Level: "L4", Default: true},
	"auth_ui":              {Default: true},
}}

// fakeSelf — самообслуживание в памяти поверх fakeViewers (ADR 0087).
type fakeSelf struct {
	fv        *fakeViewers
	mu        sync.Mutex
	exported  map[string]bool
	sanction  map[string]bool
	deleted   []string
	exportErr error
}

func (f *fakeSelf) auth(tok, pw string) (string, error) {
	f.fv.mu.Lock()
	defer f.fv.mu.Unlock()
	e, ok := f.fv.sessions[tok]
	if !ok {
		return "", viewer.ErrNoSession
	}
	if f.fv.pass[e] != pw {
		return "", viewer.ErrInvalid
	}
	return e, nil
}

func (f *fakeSelf) ExportData(_ context.Context, tok, pw string) (viewer.Export, error) {
	e, err := f.auth(tok, pw)
	if err != nil {
		return viewer.Export{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.exported[e] {
		return viewer.Export{}, viewer.ErrExportLimit
	}
	f.exported[e] = true
	return viewer.Export{JSON: []byte(`{"data":{"profile":{"email":"` + e + `"}}}`), At: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}, nil
}

func (f *fakeSelf) DeleteSelf(_ context.Context, tok, pw, confirm string) (viewer.Deleted, error) {
	f.fv.mu.Lock()
	_, live := f.fv.sessions[tok]
	f.fv.mu.Unlock()
	if !live {
		return viewer.Deleted{}, viewer.ErrNoSession
	}
	if !viewer.ConfirmWordOK(confirm) {
		return viewer.Deleted{}, viewer.ErrConfirm
	}
	e, err := f.auth(tok, pw)
	if err != nil {
		return viewer.Deleted{}, err
	}
	if f.sanction[e] {
		return viewer.Deleted{}, viewer.ErrSanctioned
	}
	f.fv.mu.Lock()
	for t, se := range f.fv.sessions {
		if se == e {
			delete(f.fv.sessions, t)
		}
	}
	delete(f.fv.pass, e)
	f.fv.mu.Unlock()
	f.mu.Lock()
	f.deleted = append(f.deleted, e)
	f.mu.Unlock()
	return viewer.Deleted{}, nil
}

func (f *fakeSelf) HasActiveSanction(_ context.Context, id int64) (bool, error) {
	f.fv.mu.Lock()
	defer f.fv.mu.Unlock()
	for e, i := range f.fv.ids {
		if i == id {
			return f.sanction[e], nil
		}
	}
	return false, nil
}

func selfServiceClient(t *testing.T, on bool) (*adminClient, *fakeViewers, *fakeSelf) {
	t.Helper()
	var fs *fakeSelf
	c, fv := viewerClient(t, func(d *Deps) {
		if on {
			d.Flags = selfServiceFlags
			fs = &fakeSelf{exported: map[string]bool{}, sanction: map[string]bool{}}
			d.SelfService = fs
		}
	})
	if fs != nil {
		fs.fv = fv
	}
	return c, fv, fs
}

func TestSelfServiceFlagOffNoRoutesOrUI(t *testing.T) {
	c, fv, _ := selfServiceClient(t, false)
	fv.add("a@example.com", "correct horse battery")
	c.viewerLogin("a@example.com", "correct horse battery", "")
	g := c.get("/account")
	tok := csrfFrom(t, g.Body.String())
	for _, s := range []string{"/account/export", "/account/delete", "Скачать мои данные", "Удалить аккаунт"} {
		if strings.Contains(g.Body.String(), s) {
			t.Errorf("флаг выключен: на странице %q", s)
		}
	}
	for _, p := range []string{"/account/export", "/account/delete"} {
		if r := c.post(p, url.Values{"_csrf": {tok}, "password": {"x"}}, nil); r.Code != http.StatusNotFound {
			t.Errorf("флаг выключен: POST %s → %d", p, r.Code)
		}
	}
	if r := c.get("/account/delete"); r.Code != http.StatusNotFound {
		t.Errorf("флаг выключен: GET /account/delete → %d", r.Code)
	}
	if r := c.get("/account/deleted"); r.Code != http.StatusNotFound {
		t.Errorf("флаг выключен: GET /account/deleted → %d", r.Code)
	}
}

func TestSelfServiceExport(t *testing.T) {
	c, fv, _ := selfServiceClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	if r := c.post("/account/export", url.Values{"password": {"x"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: POST export → %d", r.Code)
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	g := c.get("/account")
	body := g.Body.String()
	for _, s := range []string{`action="/account/export"`, "Скачать мои данные", `href="/account/delete"`, "Удалить аккаунт"} {
		if !strings.Contains(body, s) {
			t.Errorf("на странице аккаунта нет %q", s)
		}
	}
	tok := csrfFrom(t, body)
	if r := c.post("/account/export", url.Values{"password": {"correct horse battery"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/account/export", url.Values{"_csrf": {tok}, "password": {"wrong"}}, nil); r.Code != http.StatusUnauthorized ||
		strings.Contains(r.Body.String(), "PK") || r.Header().Get("Content-Disposition") != "" {
		t.Fatalf("неверный пароль: %d", r.Code)
	}
	r := c.post("/account/export", url.Values{"_csrf": {tok}, "password": {"correct horse battery"}}, nil)
	if r.Code != http.StatusOK {
		t.Fatalf("выгрузка: %d %s", r.Code, r.Body.String())
	}
	h := r.Header()
	if h.Get("Content-Type") != "application/zip" || !strings.HasPrefix(h.Get("Content-Disposition"), `attachment; filename="hentaiplus-data-20261204.zip"`) ||
		!strings.Contains(h.Get("Cache-Control"), "no-store") || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("заголовки: %v", h)
	}
	zr, err := zip.NewReader(bytes.NewReader(r.Body.Bytes()), int64(r.Body.Len()))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != viewer.ExportJSONName {
		t.Fatalf("архив: %v", err)
	}
	f, _ := zr.File[0].Open()
	b, _ := io.ReadAll(f)
	if !strings.Contains(string(b), "a@example.com") {
		t.Fatalf("data.json: %s", b)
	}
	// Повтор в течение часа — 429 и Retry-After; файл не отдаётся.
	r2 := c.post("/account/export", url.Values{"_csrf": {tok}, "password": {"correct horse battery"}}, nil)
	if r2.Code != http.StatusTooManyRequests || r2.Header().Get("Retry-After") != "3600" || r2.Header().Get("Content-Disposition") != "" ||
		!strings.Contains(r2.Body.String(), "не чаще раза в час") {
		t.Fatalf("повторная выгрузка: %d %v", r2.Code, r2.Header())
	}
}

func TestSelfServiceDelete(t *testing.T) {
	c, fv, fs := selfServiceClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	if r := c.get("/account/delete"); r.Code != http.StatusSeeOther || !strings.HasPrefix(r.Header().Get("Location"), "/account/login") {
		t.Fatalf("гость: GET delete → %d %s", r.Code, r.Header().Get("Location"))
	}
	c.viewerLogin("a@example.com", "correct horse battery", "")
	g := c.get("/account/delete")
	gb := g.Body.String()
	if g.Code != http.StatusOK || !strings.Contains(gb, "Удалённый аккаунт") || !strings.Contains(gb, "нельзя отменить") ||
		!strings.Contains(g.Header().Get("Cache-Control"), "no-store") || !strings.Contains(gb, `name="confirm"`) || !strings.Contains(gb, `name="password"`) {
		t.Fatalf("страница подтверждения: %d\n%s", g.Code, gb)
	}
	tok := csrfFrom(t, gb)
	form := func(pw, confirm string) url.Values {
		return url.Values{"_csrf": {tok}, "password": {pw}, "confirm": {confirm}}
	}
	if r := c.post("/account/delete", url.Values{"password": {"correct horse battery"}, "confirm": {"удалить"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/account/delete", form("correct horse battery", "нет"), nil); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), "Введите слово") {
		t.Fatalf("без слова подтверждения: %d", r.Code)
	}
	if r := c.post("/account/delete", form("wrong", "удалить"), nil); r.Code != http.StatusUnauthorized {
		t.Fatalf("неверный пароль: %d", r.Code)
	}
	if len(fs.deleted) != 0 {
		t.Fatal("аккаунт удалён без подтверждения")
	}
	r := c.post("/account/delete", form("correct horse battery", "  УДАЛИТЬ "), nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account/deleted" {
		t.Fatalf("удаление: %d %s", r.Code, r.Header().Get("Location"))
	}
	cleared := map[string]bool{}
	for _, ck := range r.Result().Cookies() {
		if ck.MaxAge < 0 {
			cleared[ck.Name] = true
		}
	}
	if !cleared[viewerCookieSecure] || !cleared[viewerLinkSecure] || !cleared[viewerCSRFCookie] {
		t.Fatalf("cookie не сброшены: %v", cleared)
	}
	if len(fs.deleted) != 1 || len(fv.sessions) != 0 {
		t.Fatalf("удалено %v, сессий %d", fs.deleted, len(fv.sessions))
	}
	bye := c.get("/account/deleted")
	if bye.Code != http.StatusOK || !strings.Contains(bye.Body.String(), "Аккаунт удалён") || !strings.Contains(bye.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("прощание: %d", bye.Code)
	}
	if r := c.get("/account"); r.Code != http.StatusSeeOther {
		t.Fatalf("после удаления /account → %d", r.Code)
	}
}

func TestSelfServiceDeleteSanctioned(t *testing.T) {
	c, fv, fs := selfServiceClient(t, true)
	fv.add("a@example.com", "correct horse battery")
	fs.sanction["a@example.com"] = true
	c.viewerLogin("a@example.com", "correct horse battery", "")
	g := c.get("/account/delete")
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), "удалить аккаунт самостоятельно нельзя") || strings.Contains(g.Body.String(), `name="confirm"`) {
		t.Fatalf("страница при санкции: %d", g.Code)
	}
	tok := csrfFrom(t, c.get("/account").Body.String())
	r := c.post("/account/delete", url.Values{"_csrf": {tok}, "password": {"correct horse battery"}, "confirm": {"удалить"}}, nil)
	if r.Code != http.StatusForbidden || len(fs.deleted) != 0 {
		t.Fatalf("удаление при санкции: %d %v", r.Code, fs.deleted)
	}
}
