package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/flags"
	"goanime/internal/poster"
	"goanime/internal/viewer"
)

const testPublicID = "0123456789abcdef0123456789abcdef"

func profileFlags(d *Deps) {
	d.Flags = flags.File{Flags: map[string]flags.Flag{"public_profiles": {Level: "L3", Default: true}, "auth_ui": {Default: true}}}
}

func TestPublicProfileHiddenSame404(t *testing.T) {
	c, fv := viewerClient(t, profileFlags)
	fv.add("a@example.com", "correct horse battery")
	fv.setProfile("a@example.com", testPublicID, "секретное био", "", false)
	missing := c.get("/u/" + testPublicID)
	unknown := c.get("/u/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	bad := c.get("/u/not-a-code")
	if missing.Code != http.StatusNotFound || unknown.Code != http.StatusNotFound || bad.Code != http.StatusNotFound {
		t.Fatalf("коды: hidden=%d missing=%d bad=%d", missing.Code, unknown.Code, bad.Code)
	}
	if missing.Body.String() != unknown.Body.String() || missing.Body.String() != bad.Body.String() {
		t.Fatal("тела 404 различаются — можно перечислять профили")
	}
	if strings.Contains(missing.Body.String(), "секретное био") || strings.Contains(missing.Body.String(), "a@example.com") {
		t.Fatal("скрытый профиль утекает в 404")
	}
	fv.disabled["a@example.com"] = true
	fv.setProfile("a@example.com", testPublicID, "секретное био", "", true)
	off := c.get("/u/" + testPublicID)
	if off.Code != http.StatusNotFound || off.Body.String() != unknown.Body.String() {
		t.Fatalf("заблокированный: %d", off.Code)
	}
}

func TestPublicProfileShowsSafeFields(t *testing.T) {
	c, fv := viewerClient(t, profileFlags)
	fv.add("a@example.com", "correct horse battery")
	if fv.nicks == nil {
		fv.nicks = map[string]string{}
	}
	fv.nicks["a@example.com"] = "ЛунныйКот"
	fv.setProfile("a@example.com", testPublicID, "Люблю короткометражки.", "", true)
	r := c.get("/u/" + testPublicID)
	if r.Code != http.StatusOK {
		t.Fatalf("%d %s", r.Code, r.Body.String())
	}
	body := r.Body.String()
	if !strings.Contains(body, "ЛунныйКот") || !strings.Contains(body, "Люблю короткометражки.") {
		t.Fatal("нет имени или «О себе»")
	}
	if !strings.Contains(body, "ноября 2026") && !strings.Contains(strings.ToLower(body), "november 2026") {
		t.Fatalf("нет даты регистрации: %s", body)
	}
	if strings.Contains(body, "a@example.com") || strings.Contains(strings.ToLower(body), "admin") && strings.Contains(body, "роль") {
		t.Fatal("на странице почта или роль")
	}
	if cc := r.Header().Get("Cache-Control"); !strings.Contains(cc, "private") || !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control: %s", cc)
	}
	if !strings.Contains(body, "noindex") {
		t.Fatal("нет noindex")
	}
	if strings.Contains(body, "Следить") || strings.Contains(body, "история") || strings.Contains(body, "a@example.com") {
		t.Fatal("лишние поля")
	}
}

func TestPublicProfileFlagOff(t *testing.T) {
	c, fv := viewerClient(t, nil) // флаг выключен
	fv.add("a@example.com", "correct horse battery")
	fv.setProfile("a@example.com", testPublicID, "текст", "", true)
	if r := c.get("/u/" + testPublicID); r.Code != http.StatusNotFound {
		t.Fatalf("без флага: %d", r.Code)
	}
	if r := c.viewerLogin("a@example.com", "correct horse battery", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	home := c.get("/account")
	if strings.Contains(home.Body.String(), `action="/account/profile"`) {
		t.Fatal("настройки профиля без флага")
	}
}

func TestAccountProfileOptInAndBio(t *testing.T) {
	c, fv := viewerClient(t, profileFlags)
	fv.add("a@example.com", "correct horse battery")
	if r := c.viewerLogin("a@example.com", "correct horse battery", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	g := c.get("/account")
	if g.Code != http.StatusOK || !strings.Contains(g.Body.String(), `action="/account/profile"`) {
		t.Fatalf("форма: %d", g.Code)
	}
	csrf := csrfFrom(t, g.Body.String())
	if r := c.post("/account/profile", url.Values{"public": {"1"}, "bio": {"Привет"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	r := c.post("/account/profile", url.Values{"_csrf": {csrf}, "public": {"1"}, "bio": {"Привет из профиля"}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=profile" {
		t.Fatalf("сохранение: %d %s", r.Code, r.Header().Get("Location"))
	}
	fv.mu.Lock()
	code := fv.profID["a@example.com"]
	on := fv.profOn["a@example.com"]
	bio := fv.bios["a@example.com"]
	fv.mu.Unlock()
	if !on || !viewer.ValidPublicID(code) || bio != "Привет из профиля" {
		t.Fatalf("состояние: on=%v code=%s bio=%q", on, code, bio)
	}
	page := c.get("/u/" + code)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Привет из профиля") {
		t.Fatalf("публичная страница: %d", page.Code)
	}
	// HTML и ссылки отвергаются.
	g = c.get("/account")
	csrf = csrfFrom(t, g.Body.String())
	bad := c.post("/account/profile", url.Values{"_csrf": {csrf}, "public": {"1"}, "bio": {"см. https://evil.test"}}, nil)
	if bad.Code != http.StatusUnprocessableEntity || !strings.Contains(bad.Body.String(), "простой текст") && !strings.Contains(bad.Body.String(), "plain text") {
		t.Fatalf("отклонение URL: %d %s", bad.Code, bad.Body.String())
	}
	// Скрытие: тот же код, страница 404.
	g = c.get("/account")
	csrf = csrfFrom(t, g.Body.String())
	hide := c.post("/account/profile", url.Values{"_csrf": {csrf}, "bio": {"Привет из профиля"}}, nil)
	if hide.Code != http.StatusSeeOther {
		t.Fatalf("скрытие: %d", hide.Code)
	}
	if r := c.get("/u/" + code); r.Code != http.StatusNotFound {
		t.Fatalf("после скрытия: %d", r.Code)
	}
	fv.mu.Lock()
	kept := fv.profID["a@example.com"]
	fv.mu.Unlock()
	if kept != code {
		t.Fatal("код не должен меняться при скрытии")
	}
}

func TestAccountProfileRegenerate(t *testing.T) {
	c, fv := viewerClient(t, profileFlags)
	fv.add("a@example.com", "correct horse battery")
	fv.setProfile("a@example.com", testPublicID, "ок", "", true)
	if r := c.viewerLogin("a@example.com", "correct horse battery", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	g := c.get("/account")
	r := c.post("/account/profile/regenerate", url.Values{"_csrf": {csrfFrom(t, g.Body.String())}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=profile_link" {
		t.Fatalf("смена: %d %s", r.Code, r.Header().Get("Location"))
	}
	if c.get("/u/"+testPublicID).Code != http.StatusNotFound {
		t.Fatal("старый код ещё открывается")
	}
	fv.mu.Lock()
	nw := fv.profID["a@example.com"]
	fv.mu.Unlock()
	if nw == testPublicID || !viewer.ValidPublicID(nw) {
		t.Fatalf("новый код: %s", nw)
	}
	if c.get("/u/"+nw).Code != http.StatusOK {
		t.Fatalf("новый код не открывается: %s", nw)
	}
}

func TestAvatarUploadAndServe(t *testing.T) {
	dir := t.TempDir()
	st, err := poster.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c, fv := viewerClient(t, func(d *Deps) {
		profileFlags(d)
		d.Avatars = st
	})
	fv.add("a@example.com", "correct horse battery")
	if r := c.viewerLogin("a@example.com", "correct horse battery", ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	g := c.get("/account")
	csrf := csrfFrom(t, g.Body.String())
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("_csrf", csrf)
	fw, err := w.CreateFormFile("avatar", "me.png")
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 80, B: 200, A: 255})
		}
	}
	if err := png.Encode(fw, img); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/account/profile/avatar", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := c.do(req)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/account?ok=avatar" {
		t.Fatalf("загрузка: %d %s %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	fv.mu.Lock()
	key := fv.avKeys["a@example.com"]
	fv.mu.Unlock()
	if !viewer.ValidPublicID(key) {
		t.Fatalf("ключ: %s", key)
	}
	if _, err := os.Stat(filepath.Join(dir, key+".webp")); err != nil {
		t.Fatal(err)
	}
	av := c.get(AvatarPrefix + key + ".webp")
	if av.Code != http.StatusOK || av.Header().Get("Content-Type") != "image/webp" || av.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("выдача: %d ct=%s", av.Code, av.Header().Get("Content-Type"))
	}
	fv.setProfile("a@example.com", testPublicID, "", key, true)
	page := c.get("/u/" + testPublicID)
	if !strings.Contains(page.Body.String(), AvatarPrefix+key+".webp") {
		t.Fatal("на профиле нет ссылки на аватар")
	}
}

func TestAdminClearProfileNoEmail(t *testing.T) {
	fv := newFakeViewers()
	fv.add("secret@example.com", "correct horse battery")
	if fv.nicks == nil {
		fv.nicks = map[string]string{}
	}
	fv.nicks["secret@example.com"] = "Имя"
	fv.setProfile("secret@example.com", testPublicID, "текст био", "", true)
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		profileFlags(d)
		d.Viewers, d.AdminViewers = fv, fv
	})
	fa.hasTOTP = true
	c.cookies[adminCookieSecure] = &http.Cookie{Name: adminCookieSecure, Value: fa.newTok(true)}
	page := c.get("/admin/profiles")
	if page.Code != http.StatusOK {
		t.Fatalf("список: %d %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	if strings.Contains(body, "secret@example.com") {
		t.Fatal("почта на странице модерации")
	}
	if !strings.Contains(body, "Имя") || !strings.Contains(body, "текст") && !strings.Contains(body, "О себе") {
		t.Fatal("нет имени в списке")
	}
	csrf := csrfFrom(t, body)
	r := c.post("/admin/profiles/1/name/clear", url.Values{"_csrf": {csrf}}, nil)
	if r.Code != http.StatusSeeOther {
		t.Fatalf("очистка: %d %s", r.Code, r.Body.String())
	}
	fv.mu.Lock()
	nick, log := fv.nicks["secret@example.com"], append([]string{}, fv.clears...)
	fv.mu.Unlock()
	if nick != "" {
		t.Fatal("никнейм не очищен")
	}
	joined := strings.Join(log, " ")
	if strings.Contains(joined, "secret@example.com") {
		t.Fatal("почта в журнале очистки")
	}
	// Модератор тоже заходит.
	c2, fa2 := newAdminClientWith(t, true, func(d *Deps) {
		profileFlags(d)
		d.Viewers, d.AdminViewers = fv, fv
	})
	fa2.hasTOTP, fa2.role = true, auth.RoleModerator
	c2.cookies[adminCookieSecure] = &http.Cookie{Name: adminCookieSecure, Value: fa2.newTok(true)}
	if r := c2.get("/admin/profiles"); r.Code != http.StatusOK {
		t.Fatalf("модератор: %d", r.Code)
	}
	if r := c2.get("/admin/viewers"); r.Code != http.StatusForbidden {
		t.Fatalf("модератор не должен видеть почту зрителей: %d", r.Code)
	}
}

func TestProfileAgeGate(t *testing.T) {
	c, fv := viewerClient(t, profileFlags)
	fv.add("a@example.com", "correct horse battery")
	fv.setProfile("a@example.com", testPublicID, "ок", "", true)
	r := httptest.NewRequest(http.MethodGet, "/u/"+testPublicID, nil)
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/age") {
		t.Fatalf("без age cookie: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestSWDeniesProfilePrefix(t *testing.T) {
	b, err := os.ReadFile("../../web/static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "'/u'") && !strings.Contains(s, `"/u"`) {
		t.Fatal("в DENY_PREFIXES нет /u")
	}
}
