package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/frame"
	"goanime/internal/manage"
	"goanime/web/view"
)

type fakePublicFrames struct {
	items []manage.FrameItem
	row   db.AnimeIDByFrameKeyRow
	ok    bool
}

func (f fakePublicFrames) PublicFrames(context.Context, int64, string) ([]manage.FrameItem, error) {
	return f.items, nil
}
func (f fakePublicFrames) AnimeByFrameKey(context.Context, string) (db.AnimeIDByFrameKeyRow, error) {
	return f.row, nil
}
func (f fakePublicFrames) FramesPublicOK(context.Context, int64) (bool, error) { return f.ok, nil }

func TestTitleFramesSection(t *testing.T) {
	key := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	items := []manage.FrameItem{{ID: 1, Position: 1, Key: key, Alt: "Площадь",
		URL: "/media/frames/" + key + ".webp", ThumbURL: "/media/frames/" + key + "-thumb.webp"}}
	d := deps()
	d.Flags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"title_frames": {Level: "L3", Default: true}}}
	d.Frames = fakePublicFrames{items: items, ok: true}
	rec := req(t, d, http.MethodGet, "/anime/lantern")
	b := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(b, "id=\"t-frames\"") || !strings.Contains(b, "Кадры") ||
		!strings.Contains(b, key+"-thumb.webp") || !strings.Contains(b, "data-full") || !strings.Contains(b, "/static/frames.js") {
		t.Fatalf("gallery missing: %d\n%s", rec.Code, b)
	}
	d.Flags.Flags["title_frames"] = flags.Flag{Level: "L3", Default: false}
	rec = req(t, d, http.MethodGet, "/anime/lantern")
	if strings.Contains(rec.Body.String(), "id=\"t-frames\"") {
		t.Fatal("gallery visible when flag off")
	}
}

func TestFrameMediaRights(t *testing.T) {
	dir := t.TempDir()
	st, err := frame.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	key := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := os.WriteFile(filepath.Join(dir, key+".webp"), []byte("RIFF....WEBP"), 0o640); err != nil {
		t.Fatal(err)
	}
	fl := flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"title_frames": {Level: "L3", Default: true}}}
	d := Deps{Flags: fl, FrameUploads: st, Frames: fakePublicFrames{
		row: db.AnimeIDByFrameKeyRow{ID: 7, Slug: "lantern", Status: "published"},
		ok:  false,
	}}
	h := New(d)
	get := func(age bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/media/frames/"+key+".webp", nil)
		r.Header.Set("Sec-Fetch-Dest", "image")
		if age {
			Adult(r)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if rec := get(false); rec.Code != http.StatusForbidden && rec.Code != http.StatusSeeOther {
		t.Fatalf("no age: %d", rec.Code)
	}
	if rec := get(true); rec.Code != http.StatusNotFound {
		t.Fatalf("no rights: %d", rec.Code)
	}
	d.Frames = fakePublicFrames{row: db.AnimeIDByFrameKeyRow{ID: 7, Slug: "lantern", Status: "published"}, ok: true}
	h = New(d)
	rec := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/media/frames/"+key+".webp", nil)
	r.Header.Set("Sec-Fetch-Dest", "image")
	Adult(r)
	h.ServeHTTP(rec, r)
	if rec.Code != 200 || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("with rights: %d %v", rec.Code, rec.Header())
	}
	// flag off — 404
	d.Flags.Flags["title_frames"] = flags.Flag{Level: "L3", Default: false}
	h = New(d)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("flag off: %d", rec.Code)
	}
}

func TestTitleFramesEmptyWithoutLoader(t *testing.T) {
	d := deps()
	d.Flags = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{"title_frames": {Level: "L3", Default: true}}}
	rec := req(t, d, http.MethodGet, "/anime/lantern")
	if strings.Contains(rec.Body.String(), "id=\"t-frames\"") {
		t.Fatal("gallery without loader")
	}
	_ = view.TitleFrame{}
}
