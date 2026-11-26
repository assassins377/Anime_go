package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"goanime/internal/flags"
)

func framesAdmin(t *testing.T) (*adminClient, *fakeAdmin, *fakeAdminCatalog) {
	t.Helper()
	fl := flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"title_frames": {Level: "L3", Default: true}}}
	c, fa := newAdminClientWith(t, true, func(d *Deps) { d.Flags = fl })
	fa.hasTOTP = true
	c.login("owner", "correct horse battery", nil)
	v := c.do(httptest.NewRequest(http.MethodGet, "/admin/totp", nil))
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("второй фактор: %d", r.Code)
	}
	return c, fa, c.catalog()
}

func (c *adminClient) uploadFrame(path, csrf string, file []byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("_csrf", csrf)
	if file != nil {
		fw, _ := mw.CreateFormFile("frame", "shot.png")
		_, _ = fw.Write(file)
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return c.do(r)
}

func TestAdminFramesUploadMoveDelete(t *testing.T) {
	c, _, cat := framesAdmin(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	form := url.Values{"_csrf": {tok}, "slug": {"lantern"}, "title": {"Фонарь"}, "kind": {"tv"}, "year": {"2021"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	if r := c.post("/admin/anime", form, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("create: %d", r.Code)
	}
	page := c.get("/admin/anime/1").Body.String()
	if !strings.Contains(page, "id=\"frames-h\"") || !strings.Contains(page, "Кадры") {
		t.Fatal("нет секции кадров")
	}
	png := pngBytes(t, 640, 360)
	if r := c.uploadFrame("/admin/anime/1/frames", tok, png); r.Header().Get("Location") != "/admin/anime/1?ok=frame" {
		t.Fatalf("upload: %s %d", r.Header().Get("Location"), r.Code)
	}
	if len(cat.frames[1]) != 1 {
		t.Fatalf("saved %d", len(cat.frames[1]))
	}
	if r := c.uploadFrame("/admin/anime/1/frames", tok, []byte("<svg></svg>")); r.Header().Get("Location") != "/admin/anime/1?e=frame_format" {
		t.Fatalf("bad format: %s", r.Header().Get("Location"))
	}
	fid := cat.frames[1][0].ID
	if r := c.post("/admin/anime/1/frames/"+strconv.FormatInt(fid, 10)+"/move", url.Values{"_csrf": {tok}, "dir": {"up"}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=nochange" {
		t.Fatalf("move start: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/anime/1/frames/"+strconv.FormatInt(fid, 10)+"/delete", url.Values{"_csrf": {tok}, "code": {"1"}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=code" || len(cat.frames[1]) != 1 {
		t.Fatalf("delete without code: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/anime/1/frames/"+strconv.FormatInt(fid, 10)+"/delete", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/anime/1?ok=frame_deleted" || len(cat.frames[1]) != 0 {
		t.Fatalf("delete: %s n=%d", r.Header().Get("Location"), len(cat.frames[1]))
	}
}

func TestAdminFramesRejectDemo(t *testing.T) {
	c, _, cat := framesAdmin(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	form := url.Values{"_csrf": {tok}, "slug": {"demo-lantern"}, "title": {"Демо"}, "kind": {"tv"}, "year": {"2026"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	if r := c.post("/admin/anime", form, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("create: %d", r.Code)
	}
	page := c.get("/admin/anime/1").Body.String()
	if !strings.Contains(page, "Для демо-карточек") {
		t.Fatal("нет предупреждения про демо")
	}
	if r := c.uploadFrame("/admin/anime/1/frames", tok, pngBytes(t, 640, 360)); r.Header().Get("Location") != "/admin/anime/1?e=frame_demo" {
		t.Fatalf("demo upload: %s", r.Header().Get("Location"))
	}
	if len(cat.frames[1]) != 0 {
		t.Fatal("demo saved a frame")
	}
}

func TestAdminFramesFlagOff(t *testing.T) {
	c, _, _ := adminIn(t) // flags empty — title_frames выключен
	tok := csrfFrom(t, c.get("/admin").Body.String())
	form := url.Values{"_csrf": {tok}, "slug": {"lantern"}, "title": {"Фонарь"}, "kind": {"tv"}, "year": {"2021"}, "age_rating": {"18+"}, "release_status": {"completed"}}
	if r := c.post("/admin/anime", form, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("create: %d", r.Code)
	}
	if strings.Contains(c.get("/admin/anime/1").Body.String(), "id=\"frames-h\"") {
		t.Fatal("секция видна при выключенном флаге")
	}
	if r := c.uploadFrame("/admin/anime/1/frames", tok, pngBytes(t, 640, 360)); r.Code != http.StatusNotFound {
		t.Fatalf("upload without flag: %d %s", r.Code, r.Header().Get("Location"))
	}
}
