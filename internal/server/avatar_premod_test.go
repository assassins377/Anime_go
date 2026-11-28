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
	"strconv"
	"strings"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/avatar"
	"goanime/internal/flags"
	"goanime/internal/poster"
	"goanime/internal/viewer"
)

const (
	premodEmail = "a@example.com"
	premodPass  = "correct horse battery"
	oldAvatar   = "11111111111111111111111111111111"
)

func premodFlags(on bool) func(*Deps) {
	return func(d *Deps) {
		d.Flags = flags.File{Flags: map[string]flags.Flag{
			"public_profiles": {Level: "L3", Default: true}, "auth_ui": {Default: true},
			"avatar_premoderation": {Level: "L3", Default: on},
		}}
	}
}

func avatarPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 200, G: uint8(x * 3), B: uint8(y * 3), A: 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// uploadAvatar отправляет форму загрузки аватара от имени вошедшего зрителя.
func uploadAvatar(t *testing.T, c *adminClient) *httptest.ResponseRecorder {
	t.Helper()
	g := c.get("/account")
	if g.Code != http.StatusOK {
		t.Fatalf("GET /account: %d", g.Code)
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("_csrf", csrfFrom(t, g.Body.String()))
	fw, err := w.CreateFormFile("avatar", "me.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(avatarPNG(t)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/account/profile/avatar", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.do(req)
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// premodViewer — зритель с профилем, одобренным аватаром oldAvatar (файл есть) и клиент с каталогом аватаров.
func premodViewer(t *testing.T, on bool) (c *adminClient, fv *fakeViewers, dir string, st *poster.Store) {
	t.Helper()
	dir = t.TempDir()
	var err error
	if st, err = poster.Open(dir); err != nil {
		t.Fatal(err)
	}
	c, fv = viewerClient(t, func(d *Deps) {
		premodFlags(on)(d)
		d.Avatars = st
	})
	fv.add(premodEmail, premodPass)
	fv.setProfile(premodEmail, testPublicID, "", oldAvatar, true)
	if err := os.WriteFile(filepath.Join(dir, oldAvatar+".webp"), []byte("RIFFold"), 0o640); err != nil {
		t.Fatal(err)
	}
	if r := c.viewerLogin(premodEmail, premodPass, ""); r.Code != http.StatusSeeOther {
		t.Fatalf("вход: %d", r.Code)
	}
	return c, fv, dir, st
}

func TestAvatarPremodPendingNotPublic(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, true)
	r := uploadAvatar(t, c)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=avatar_pending" {
		t.Fatalf("загрузка: %d %s %s", r.Code, r.Header().Get("Location"), r.Body.String())
	}
	fv.mu.Lock()
	key, approved := fv.avPend[premodEmail], fv.avKeys[premodEmail]
	fv.mu.Unlock()
	if !viewer.ValidPublicID(key) || approved != oldAvatar {
		t.Fatalf("состояние: pending=%q approved=%q", key, approved)
	}
	if !exists(filepath.Join(dir, "pending", key+".webp")) || exists(filepath.Join(dir, key+".webp")) {
		t.Fatal("файл заявки должен лежать только в pending/")
	}
	// Публично заявка недоступна ни по одному URL; прежний файл остаётся.
	for _, p := range []string{AvatarPrefix + key + ".webp", AvatarPrefix + "pending/" + key + ".webp", AvatarPrefix + "pending%2F" + key + ".webp", AvatarPrefix + "pending"} {
		if g := c.get(p); g.Code != http.StatusNotFound {
			t.Fatalf("%s: %d, ждали 404", p, g.Code)
		}
	}
	if g := c.get(AvatarPrefix + oldAvatar + ".webp"); g.Code != http.StatusOK {
		t.Fatalf("прежний аватар: %d", g.Code)
	}
	// Публичный профиль (в том числе для самого владельца) показывает прежний аватар, не заявку.
	page := c.get("/u/" + testPublicID).Body.String()
	if !strings.Contains(page, AvatarPrefix+oldAvatar+".webp") || strings.Contains(page, key) {
		t.Fatal("на публичном профиле должен быть только прежний одобренный аватар")
	}
	// Настройки: сообщение о проверке, без ссылки на файл заявки.
	acc := c.get("/account").Body.String()
	if !strings.Contains(acc, "на проверке") || strings.Contains(acc, key) || !strings.Contains(acc, AvatarPrefix+oldAvatar+".webp") {
		t.Fatal("в настройках: нет сообщения о проверке или виден файл заявки")
	}
	// Без сессии персонала файл заявки не открывается.
	anon, _ := newAdminClientWith(t, true, func(d *Deps) { premodFlags(true)(d); d.Viewers, d.AdminViewers, d.Avatars = fv, fv, mustOpen(t, dir) })
	if g := anon.get("/admin/avatars/pending/" + key + ".webp"); g.Code == http.StatusOK || strings.Contains(g.Header().Get("Content-Type"), "webp") {
		t.Fatalf("без сессии персонала: %d", g.Code)
	}
	// Повторная загрузка заменяет заявку, старый файл заявки удаляется.
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("повторная загрузка: %d", r.Code)
	}
	fv.mu.Lock()
	key2 := fv.avPend[premodEmail]
	fv.mu.Unlock()
	if key2 == key || exists(filepath.Join(dir, "pending", key+".webp")) || !exists(filepath.Join(dir, "pending", key2+".webp")) {
		t.Fatalf("замена заявки: %s → %s", key, key2)
	}
}

func mustOpen(t *testing.T, dir string) *poster.Store {
	t.Helper()
	st, err := poster.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// staffClient — клиент персонала с теми же зрителями и каталогом аватаров.
func staffClient(t *testing.T, fv *fakeViewers, dir, role string) *adminClient {
	t.Helper()
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		premodFlags(true)(d)
		d.Viewers, d.AdminViewers, d.Avatars = fv, fv, mustOpen(t, dir)
	})
	fa.hasTOTP, fa.role = true, role
	c.cookies[adminCookieSecure] = &http.Cookie{Name: adminCookieSecure, Value: fa.newTok(true)}
	return c
}

func TestAvatarPremodApproveRejectQueue(t *testing.T) {
	c, fv, dir, st := premodViewer(t, true)
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("загрузка: %d", r.Code)
	}
	fv.mu.Lock()
	key := fv.avPend[premodEmail]
	fv.mu.Unlock()
	staff := staffClient(t, fv, dir, auth.RoleAdmin)

	page := staff.get("/admin/avatars")
	body := page.Body.String()
	if page.Code != http.StatusOK || !strings.Contains(body, "/admin/avatars/pending/"+key+".webp") || strings.Contains(body, premodEmail) || !strings.Contains(body, "заменит текущий аватар") {
		t.Fatalf("очередь: %d %s", page.Code, body)
	}
	img := staff.get("/admin/avatars/pending/" + key + ".webp")
	if img.Code != http.StatusOK || img.Header().Get("Content-Type") != "image/webp" || img.Header().Get("Cache-Control") != "private, no-store" || img.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("миниатюра: %d %v", img.Code, img.Header())
	}
	for _, bad := range []string{"/admin/avatars/pending/zzz.webp", "/admin/avatars/pending/" + key, "/admin/avatars/pending/" + strings.Repeat("a", 32) + ".webp"} {
		if g := staff.get(bad); g.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", bad, g.Code)
		}
	}
	csrf := csrfFrom(t, body)

	// Чужой ключ (заявка заменена) — ничего не публикуется.
	r := staff.post("/admin/avatars/1/approve", url.Values{"_csrf": {csrf}, "key": {strings.Repeat("b", 32)}}, nil)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "e=avatar_stale") {
		t.Fatalf("устаревшая заявка: %d %s", r.Code, r.Header().Get("Location"))
	}
	if !exists(filepath.Join(dir, "pending", key+".webp")) {
		t.Fatal("файл заявки потерян")
	}
	// Отклонение без причины и с управляющим символом отвергается; файл на месте.
	for _, why := range []string{"", "  ", "до", "плохо\x07"} {
		r = staff.post("/admin/avatars/1/reject", url.Values{"_csrf": {csrf}, "key": {key}, "reason": {why}}, nil)
		if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "e=avatar_reason") {
			t.Fatalf("причина %q: %d %s", why, r.Code, r.Header().Get("Location"))
		}
	}
	if !exists(filepath.Join(dir, "pending", key+".webp")) {
		t.Fatal("файл заявки удалён без решения")
	}
	// Отклонение с причиной: файл удалён, прежний аватар остаётся, владелец видит причину.
	r = staff.post("/admin/avatars/1/reject", url.Values{"_csrf": {csrf}, "key": {key}, "reason": {"Недопустимое  изображение"}}, nil)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "ok=avatar_rejected") {
		t.Fatalf("отклонение: %d %s", r.Code, r.Header().Get("Location"))
	}
	if exists(filepath.Join(dir, "pending", key+".webp")) || exists(filepath.Join(dir, key+".webp")) {
		t.Fatal("отклонённый файл не удалён")
	}
	fv.mu.Lock()
	approved, pend, why := fv.avKeys[premodEmail], fv.avPend[premodEmail], fv.avWhy[premodEmail]
	fv.mu.Unlock()
	if approved != oldAvatar || pend != "" || why != "Недопустимое изображение" {
		t.Fatalf("после отклонения: approved=%q pending=%q why=%q", approved, pend, why)
	}
	acc := c.get("/account").Body.String()
	if !strings.Contains(acc, "Недопустимое изображение") || !strings.Contains(acc, `action="/account/profile/avatar/dismiss"`) {
		t.Fatal("владелец не видит причину отклонения")
	}
	if !strings.Contains(c.get("/u/"+testPublicID).Body.String(), AvatarPrefix+oldAvatar+".webp") {
		t.Fatal("после отклонения пропал прежний аватар")
	}
	// Закрыть сообщение.
	d := c.post("/account/profile/avatar/dismiss", url.Values{"_csrf": {csrfFrom(t, acc)}}, nil)
	if d.Code != http.StatusSeeOther || strings.Contains(c.get("/account").Body.String(), "Недопустимое изображение") {
		t.Fatalf("закрытие: %d", d.Code)
	}

	// Новая загрузка и одобрение: файл публикуется, прежний удаляется, заявка пуста.
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("загрузка 2: %d", r.Code)
	}
	fv.mu.Lock()
	key2 := fv.avPend[premodEmail]
	fv.mu.Unlock()
	csrf = csrfFrom(t, staff.get("/admin/avatars").Body.String())
	r = staff.post("/admin/avatars/1/approve", url.Values{"_csrf": {csrf}, "key": {key2}}, nil)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "ok=avatar_approved") {
		t.Fatalf("одобрение: %d %s", r.Code, r.Header().Get("Location"))
	}
	if !exists(filepath.Join(dir, key2+".webp")) || exists(filepath.Join(dir, "pending", key2+".webp")) || exists(filepath.Join(dir, oldAvatar+".webp")) {
		t.Fatal("файлы после одобрения")
	}
	fv.mu.Lock()
	approved, pend, log := fv.avKeys[premodEmail], fv.avPend[premodEmail], strings.Join(fv.avLog, "|")
	fv.mu.Unlock()
	if approved != key2 || pend != "" || !strings.Contains(log, "reject "+key) || !strings.Contains(log, "approve "+key2) || strings.Contains(log, premodEmail) {
		t.Fatalf("после одобрения: approved=%q pending=%q log=%q", approved, pend, log)
	}
	if av := c.get(AvatarPrefix + key2 + ".webp"); av.Code != http.StatusOK {
		t.Fatalf("одобренный аватар: %d", av.Code)
	}
	if !strings.Contains(c.get("/u/"+testPublicID).Body.String(), AvatarPrefix+key2+".webp") {
		t.Fatal("одобренный аватар не показан")
	}
	if g := staff.get("/admin/avatars"); !strings.Contains(g.Body.String(), "Заявок нет") {
		t.Fatal("очередь не пуста")
	}
	_ = st
}

func TestAvatarPremodApproveMissingFile(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, true)
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("загрузка: %d", r.Code)
	}
	fv.mu.Lock()
	key := fv.avPend[premodEmail]
	fv.mu.Unlock()
	if err := os.Remove(filepath.Join(dir, "pending", key+".webp")); err != nil {
		t.Fatal(err)
	}
	staff := staffClient(t, fv, dir, auth.RoleAdmin)
	csrf := csrfFrom(t, staff.get("/admin/avatars").Body.String())
	r := staff.post("/admin/avatars/1/approve", url.Values{"_csrf": {csrf}, "key": {key}}, nil)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "e=avatar_stale") {
		t.Fatalf("нет файла: %d %s", r.Code, r.Header().Get("Location"))
	}
	fv.mu.Lock()
	approved := fv.avKeys[premodEmail]
	fv.mu.Unlock()
	if approved != oldAvatar {
		t.Fatalf("одобренный аватар изменился: %q", approved)
	}
}

func TestAvatarPremodModeratorAccess(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, true)
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("загрузка: %d", r.Code)
	}
	fv.mu.Lock()
	key := fv.avPend[premodEmail]
	fv.mu.Unlock()
	mod := staffClient(t, fv, dir, auth.RoleModerator)
	page := mod.get("/admin/avatars")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), `href="/admin/avatars"`) {
		t.Fatalf("модератор: очередь %d", page.Code)
	}
	if g := mod.get("/admin/avatars/pending/" + key + ".webp"); g.Code != http.StatusOK {
		t.Fatalf("модератор: миниатюра %d", g.Code)
	}
	// Решение модератора — без ключа доступа (ADR 0076): одно подтверждённое MFA-сессией действие.
	csrf := csrfFrom(t, page.Body.String())
	r := mod.post("/admin/avatars/1/reject", url.Values{"_csrf": {csrf}, "key": {key}, "reason": {"Не подходит"}}, nil)
	if r.Code != http.StatusSeeOther || !strings.Contains(r.Header().Get("Location"), "ok=avatar_rejected") {
		t.Fatalf("отклонение модератором: %d %s", r.Code, r.Header().Get("Location"))
	}
	fv.mu.Lock()
	log := strings.Join(fv.avLog, "|")
	fv.mu.Unlock()
	if !strings.Contains(log, "reject "+key) {
		t.Fatalf("журнал: %q", log)
	}
}

func TestAvatarPremodFlagOffPublishesImmediately(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, false)
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=avatar" {
		t.Fatalf("загрузка: %d %s", r.Code, r.Header().Get("Location"))
	}
	fv.mu.Lock()
	key, pend := fv.avKeys[premodEmail], fv.avPend[premodEmail]
	fv.mu.Unlock()
	if key == oldAvatar || !viewer.ValidPublicID(key) || pend != "" {
		t.Fatalf("состояние: approved=%q pending=%q", key, pend)
	}
	if !exists(filepath.Join(dir, key+".webp")) || exists(filepath.Join(dir, oldAvatar+".webp")) {
		t.Fatal("файлы при выключенном флаге")
	}
	if g := c.get(AvatarPrefix + key + ".webp"); g.Code != http.StatusOK {
		t.Fatalf("выдача: %d", g.Code)
	}
	// Очередь и маршруты персонала отсутствуют.
	staff, fa := newAdminClientWith(t, true, func(d *Deps) {
		premodFlags(false)(d)
		d.Viewers, d.AdminViewers, d.Avatars = fv, fv, mustOpen(t, dir)
	})
	fa.hasTOTP = true
	staff.cookies[adminCookieSecure] = &http.Cookie{Name: adminCookieSecure, Value: fa.newTok(true)}
	if g := staff.get("/admin/avatars"); g.Code != http.StatusNotFound {
		t.Fatalf("очередь при выключенном флаге: %d", g.Code)
	}
	acc := c.get("/account").Body.String()
	if strings.Contains(acc, "появится после проверки") {
		t.Fatal("подсказка о проверке при выключенном флаге")
	}
}

func TestAvatarPremodReuploadLimit(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, true)
	for i := 0; i < 3; i++ {
		if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
			t.Fatalf("загрузка %d: %d", i+1, r.Code)
		}
	}
	fv.mu.Lock()
	before := fv.avPend[premodEmail]
	fv.mu.Unlock()
	r := uploadAvatar(t, c)
	if r.Code != http.StatusTooManyRequests {
		t.Fatalf("4-я загрузка: %d", r.Code)
	}
	// Интервал пополнения — 1 заявка в 10 минут (до 6 в час): ждать не меньше 600 с, не доли секунды.
	if n, err := strconv.Atoi(r.Header().Get("Retry-After")); err != nil || n < 300 {
		t.Fatalf("Retry-After=%q для лимита премодерации", r.Header().Get("Retry-After"))
	}
	// Отказ по лимиту не должен ничего менять: ни заявки в БД, ни файлов.
	fv.mu.Lock()
	after := fv.avPend[premodEmail]
	fv.mu.Unlock()
	if after != before {
		t.Fatalf("после 429 заявка изменилась: %q → %q", before, after)
	}
	es, err := os.ReadDir(filepath.Join(dir, "pending"))
	if err != nil || len(es) != 1 || es[0].Name() != before+".webp" {
		t.Fatalf("pending/ после 429: %v %v", es, err)
	}
}

func TestAvatarPremodDeleteClearsPending(t *testing.T) {
	c, fv, dir, _ := premodViewer(t, true)
	if r := uploadAvatar(t, c); r.Code != http.StatusSeeOther {
		t.Fatalf("загрузка: %d", r.Code)
	}
	fv.mu.Lock()
	key := fv.avPend[premodEmail]
	fv.mu.Unlock()
	csrf := csrfFrom(t, c.get("/account").Body.String())
	r := c.post("/account/profile/avatar/delete", url.Values{"_csrf": {csrf}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/account?ok=avatar_del" {
		t.Fatalf("удаление: %d %s", r.Code, r.Header().Get("Location"))
	}
	if exists(filepath.Join(dir, "pending", key+".webp")) || exists(filepath.Join(dir, oldAvatar+".webp")) {
		t.Fatal("файлы после удаления")
	}
	fv.mu.Lock()
	approved, pend := fv.avKeys[premodEmail], fv.avPend[premodEmail]
	fv.mu.Unlock()
	if approved != "" || pend != "" {
		t.Fatalf("после удаления: %q %q", approved, pend)
	}
}

func TestAvatarPremodRouteCaps(t *testing.T) {
	for _, k := range []string{"GET /admin/avatars", "GET /admin/avatars/pending/:key", "POST /admin/avatars/:id/approve", "POST /admin/avatars/:id/reject"} {
		if adminRouteCaps[k] != auth.CapModeration {
			t.Errorf("%s: право %q, ждали moderation", k, adminRouteCaps[k])
		}
	}
	if avatar.MaxBytes != 2<<20 {
		t.Fatal("лимит файла аватара изменился: обновите ADR 0076")
	}
}
