package server

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/frame"
	"goanime/internal/manage"
	"goanime/web/view"
)

func (f *fakeAdminCatalog) Terms(_ context.Context, k manage.TermKind) ([]manage.Term, error) {
	return f.terms[k], nil
}
func (f *fakeAdminCatalog) CreateTerm(_ context.Context, a manage.Actor, k manage.TermKind, slug, name, nameEn string) (int64, error) {
	if name == "" {
		return 0, manage.Invalid{"name": "Название: от 1 до 64 символов."}
	}
	for _, t := range f.terms[k] {
		if t.Slug == slug {
			return 0, manage.ErrConflict
		}
	}
	f.n++
	f.terms[k] = append(f.terms[k], manage.Term{ID: f.n, Slug: slug, Name: name, NameEn: nameEn})
	f.audit(a, string(k)+".create", f.n)
	return f.n, nil
}
func (f *fakeAdminCatalog) RenameTerm(_ context.Context, a manage.Actor, k manage.TermKind, id int64, name, nameEn string) error {
	for i, t := range f.terms[k] {
		if t.ID == id {
			if name == "" {
				return manage.Invalid{"name": "Название: от 1 до 64 символов."}
			}
			f.terms[k][i].Name = name
			f.audit(a, string(k)+".update", id)
			return nil
		}
	}
	return manage.ErrNotFound
}
func (f *fakeAdminCatalog) DeleteTerm(_ context.Context, a manage.Actor, k manage.TermKind, id int64) error {
	for i, t := range f.terms[k] {
		if t.ID == id {
			if t.Uses > 0 {
				return manage.ErrInUse
			}
			f.terms[k] = slices.Delete(f.terms[k], i, i+1)
			f.audit(a, string(k)+".delete", id)
			return nil
		}
	}
	return manage.ErrNotFound
}
func (f *fakeAdminCatalog) lk(id int64) *manage.Links {
	if f.links[id] == nil {
		f.links[id] = &manage.Links{}
	}
	return f.links[id]
}
func (f *fakeAdminCatalog) AnimeLinks(_ context.Context, id int64) (manage.Links, error) {
	return *f.lk(id), nil
}
func (f *fakeAdminCatalog) SetTerms(_ context.Context, a manage.Actor, id int64, g, s []int64) error {
	if f.anime[id] == nil {
		return manage.ErrNotFound
	}
	f.lk(id).Genres, f.lk(id).Studios = g, s
	f.audit(a, "anime.terms", id)
	return nil
}
func (f *fakeAdminCatalog) AddRelation(_ context.Context, a manage.Actor, id int64, slug, kind string) error {
	for _, x := range f.anime {
		if x.Slug == slug {
			if x.ID == id {
				return manage.ErrSelf
			}
			f.lk(id).Relations = append(f.lk(id).Relations, db.AdminListRelationsRow{RelatedID: x.ID, Kind: db.RelationKind(kind), Slug: slug, Title: x.Title})
			f.audit(a, "anime.relate", id)
			return nil
		}
	}
	return manage.Invalid{"related": "Тайтл с таким слагом не найден."}
}
func (f *fakeAdminCatalog) DeleteRelation(_ context.Context, a manage.Actor, id, rid int64) error {
	l := f.lk(id)
	for i, r := range l.Relations {
		if r.RelatedID == rid {
			l.Relations = slices.Delete(l.Relations, i, i+1)
			f.audit(a, "anime.unrelate", id)
			return nil
		}
	}
	return manage.ErrNotFound
}
func (f *fakeAdminCatalog) SetFeatured(_ context.Context, a manage.Actor, id int64, rank int) error {
	x := f.anime[id]
	if x == nil {
		return manage.ErrNotFound
	}
	for _, o := range f.anime {
		if o.ID != id && rank > 0 && o.FeaturedRank.Valid && int(o.FeaturedRank.Int16) == rank {
			return manage.ErrConflict
		}
	}
	x.FeaturedRank = pgtype.Int2{Int16: int16(rank), Valid: rank > 0}
	f.audit(a, "anime.featured", id)
	return nil
}
func (f *fakeAdminCatalog) SetPoster(_ context.Context, a manage.Actor, id int64, img []byte, _ int) (manage.PosterResult, error) {
	x := f.anime[id]
	if x == nil {
		return manage.PosterResult{}, manage.ErrNotFound
	}
	f.lastImg = img
	key := fmt.Sprintf("%032x", id)
	x.PosterKey = pgtype.Text{String: key, Valid: true}
	f.audit(a, "anime.poster", id)
	return manage.PosterResult{Slug: x.Slug, Key: key}, nil
}
func (f *fakeAdminCatalog) DeletePoster(_ context.Context, a manage.Actor, id int64) (string, error) {
	x := f.anime[id]
	if x == nil {
		return "", manage.ErrNotFound
	}
	if !x.PosterKey.Valid {
		return "", manage.ErrNoChange
	}
	x.PosterKey = pgtype.Text{}
	f.audit(a, "anime.poster_delete", id)
	return x.Slug, nil
}
func (f *fakeAdminCatalog) PostersEnabled() bool { return f.posters }

func (f *fakeAdminCatalog) FramesEnabled() bool { return f.framesOn }

func (f *fakeAdminCatalog) ListFrames(_ context.Context, animeID int64) ([]manage.FrameItem, error) {
	return append([]manage.FrameItem(nil), f.frames[animeID]...), nil
}

func (f *fakeAdminCatalog) FramesPublicOK(_ context.Context, animeID int64) (bool, error) {
	return f.pubOK[animeID], nil
}

func (f *fakeAdminCatalog) AddFrame(_ context.Context, a manage.Actor, animeID int64, _, _ []byte, alt string) (manage.FrameItem, error) {
	if f.anime[animeID] != nil && len(f.anime[animeID].Slug) >= 5 && f.anime[animeID].Slug[:5] == "demo-" {
		return manage.FrameItem{}, frame.ErrDemo
	}
	if len(f.frames[animeID]) >= 8 {
		return manage.FrameItem{}, frame.ErrFull
	}
	f.nextFrame++
	it := manage.FrameItem{ID: f.nextFrame, Position: len(f.frames[animeID]) + 1, Key: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Alt: alt,
		URL: "/media/frames/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.webp", ThumbURL: "/media/frames/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-thumb.webp"}
	f.frames[animeID] = append(f.frames[animeID], it)
	f.audit(a, "anime.frame_add", animeID)
	return it, nil
}

func (f *fakeAdminCatalog) DeleteFrame(_ context.Context, a manage.Actor, animeID, frameID int64) error {
	list := f.frames[animeID]
	for i, it := range list {
		if it.ID == frameID {
			f.frames[animeID] = append(list[:i], list[i+1:]...)
			f.audit(a, "anime.frame_delete", frameID)
			return nil
		}
	}
	return manage.ErrNotFound
}

func (f *fakeAdminCatalog) MoveFrame(_ context.Context, a manage.Actor, animeID, frameID int64, dir string) error {
	list := f.frames[animeID]
	for i, it := range list {
		if it.ID != frameID {
			continue
		}
		j := i - 1
		if dir == "down" {
			j = i + 1
		}
		if j < 0 || j >= len(list) {
			return manage.ErrNoChange
		}
		list[i], list[j] = list[j], list[i]
		list[i].Position, list[j].Position = i+1, j+1
		f.frames[animeID] = list
		f.audit(a, "anime.frame_reorder", frameID)
		return nil
	}
	return manage.ErrNotFound
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (c *adminClient) upload(path, csrf string, file []byte) *httptest.ResponseRecorder {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	_ = mw.WriteField("_csrf", csrf)
	if file != nil {
		fw, _ := mw.CreateFormFile("poster", "photo.png") // имя и тип клиента не учитываются
		_, _ = fw.Write(file)
	}
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, path, &b)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	return c.do(r)
}

func TestAdminStage4(t *testing.T) {
	c, _, cat := adminIn(t)
	tok := csrfFrom(t, c.get("/admin").Body.String())
	mk := func(slug string) {
		form := url.Values{"_csrf": {tok}, "slug": {slug}, "title": {strings.ToUpper(slug)}, "kind": {"tv"}, "year": {"2020"}, "age_rating": {"18+"}, "release_status": {"completed"}}
		if r := c.post("/admin/anime", form, nil); r.Code != http.StatusSeeOther {
			t.Fatalf("создание %s: %d", slug, r.Code)
		}
	}
	mk("one")
	mk("two")

	if r := c.get("/admin/genres"); r.Code != 200 || !strings.Contains(r.Body.String(), "<h1>Жанры</h1>") {
		t.Fatalf("/admin/genres: %d", r.Code)
	}
	if r := c.post("/admin/genres", url.Values{"_csrf": {tok}, "slug": {"drama"}, "name": {"Драма"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("жанр: %d", r.Code)
	}
	if r := c.post("/admin/genres", url.Values{"_csrf": {tok}, "slug": {"drama"}, "name": {"Драма"}}, nil); r.Code != http.StatusConflict {
		t.Fatalf("дубль жанра: %d", r.Code)
	}
	if r := c.post("/admin/studios", url.Values{"_csrf": {tok}, "slug": {"x"}, "name": {""}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("пустая студия: %d", r.Code)
	}
	if r := c.post("/admin/studios", url.Values{"_csrf": {tok}, "slug": {"mappa"}, "name": {"MAPPA"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("студия: %d", r.Code)
	}
	gid := cat.terms[manage.Genre][0].ID
	sid := cat.terms[manage.Studio][0].ID
	if r := c.post(fmt.Sprintf("/admin/genres/%d", gid), url.Values{"_csrf": {tok}, "name": {"Драма!"}}, nil); r.Code != http.StatusSeeOther || cat.terms[manage.Genre][0].Name != "Драма!" {
		t.Fatalf("переименование: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/terms", url.Values{"_csrf": {tok}, "genre": {fmt.Sprint(gid)}, "studio": {fmt.Sprint(sid)}}, nil); r.Code != http.StatusSeeOther ||
		!slices.Equal(cat.links[1].Genres, []int64{gid}) {
		t.Fatalf("жанры тайтла: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/terms", url.Values{"_csrf": {tok}, "genre": {"x"}}, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("мусор в id: %d", r.Code)
	}
	page := c.get("/admin/anime/1").Body.String()
	if !strings.Contains(page, fmt.Sprintf(`value="%d" checked`, gid)) {
		t.Fatal("флажок жанра не отмечен")
	}
	if r := c.post("/admin/anime/1/featured", url.Values{"_csrf": {tok}, "rank": {"3"}}, nil); r.Code != http.StatusSeeOther || cat.anime[1].FeaturedRank.Int16 != 3 {
		t.Fatalf("подборка: %d", r.Code)
	}
	if r := c.post("/admin/anime/2/featured", url.Values{"_csrf": {tok}, "rank": {"3"}}, nil); r.Header().Get("Location") != "/admin/anime/2?e=featured_taken" {
		t.Fatalf("занятая позиция: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/anime/2/featured", url.Values{"_csrf": {tok}, "rank": {"101"}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("позиция 101: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/featured", url.Values{"_csrf": {tok}, "rank": {""}}, nil); r.Code != http.StatusSeeOther || cat.anime[1].FeaturedRank.Valid {
		t.Fatal("снятие из подборки")
	}
	if r := c.post("/admin/anime/1/relations", url.Values{"_csrf": {tok}, "related": {"two"}, "kind": {"sequel"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatalf("связь: %d", r.Code)
	}
	if r := c.post("/admin/anime/1/relations", url.Values{"_csrf": {tok}, "related": {"one"}, "kind": {"sequel"}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=related_self" {
		t.Fatal("связь с собой")
	}
	if r := c.post("/admin/anime/1/relations", url.Values{"_csrf": {tok}, "related": {"nope"}, "kind": {"sequel"}}, nil); r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), `value="nope"`) {
		t.Fatalf("несуществующий слаг: %d", r.Code)
	}
	if !strings.Contains(c.get("/admin/anime/1").Body.String(), "Сиквел") {
		t.Fatal("связь не показана")
	}
	if r := c.post("/admin/anime/1/relations/2/delete", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusSeeOther || len(cat.links[1].Relations) != 0 {
		t.Fatalf("удаление связи: %d", r.Code)
	}
	if r := c.post(fmt.Sprintf("/admin/genres/%d/delete", gid), url.Values{"_csrf": {tok}, "code": {"1"}}, nil); r.Header().Get("Location") != "/admin/genres?e=code" || len(cat.terms[manage.Genre]) != 1 {
		t.Fatal("жанр удалён без кода")
	}
	cat.terms[manage.Genre][0].Uses = 1
	if r := c.post(fmt.Sprintf("/admin/genres/%d/delete", gid), url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/genres?e=in_use" {
		t.Fatal("используемый жанр")
	}
	cat.terms[manage.Genre][0].Uses = 0
	if r := c.post(fmt.Sprintf("/admin/genres/%d/delete", gid), url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/genres?ok=deleted" || len(cat.terms[manage.Genre]) != 0 {
		t.Fatal("удаление жанра")
	}

	if r := c.upload("/admin/anime/1/poster", "", pngBytes(t, 300, 400)); r.Code != http.StatusForbidden || cat.lastImg != nil {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.upload("/admin/anime/1/poster", tok, []byte("<svg xmlns='http://www.w3.org/2000/svg'><script>alert(1)</script></svg>")); r.Header().Get("Location") != "/admin/anime/1?e=poster_format" {
		t.Fatalf("svg: %s", r.Header().Get("Location"))
	}
	if r := c.upload("/admin/anime/1/poster", tok, pngBytes(t, 50, 50)); r.Header().Get("Location") != "/admin/anime/1?e=poster_small" {
		t.Fatalf("маленький: %s", r.Header().Get("Location"))
	}
	if r := c.upload("/admin/anime/1/poster", tok, nil); r.Header().Get("Location") != "/admin/anime/1?e=poster_none" {
		t.Fatalf("без файла: %s", r.Header().Get("Location"))
	}
	if r := c.upload("/admin/anime/1/poster", tok, bytes.Repeat([]byte{0}, 6<<20)); r.Header().Get("Location") != "/admin/anime/1?e=poster_big" {
		t.Fatalf("большой: %d %s", r.Code, r.Header().Get("Location"))
	}
	big := pngBytes(t, 1200, 1800)
	r := c.upload("/admin/anime/1/poster", tok, big)
	if r.Header().Get("Location") != "/admin/anime/1?ok=poster" || !bytes.HasPrefix(cat.lastImg, []byte("RIFF")) {
		t.Fatalf("загрузка: %d %s", r.Code, r.Header().Get("Location"))
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(cat.lastImg))
	if err != nil || format != "webp" || cfg.Width != 600 || cfg.Height != 900 {
		t.Fatalf("перекодирование: %v %s %+v", err, format, cfg)
	}
	key := fmt.Sprintf("%032x", 1)
	if view.Cover(1, "one") != "/media/posters/"+key+".webp" || !strings.Contains(c.get("/admin/anime/1").Body.String(), key+".webp") {
		t.Fatal("постер не подключён")
	}
	if r := c.post("/admin/anime/1/poster/delete", url.Values{"_csrf": {tok}, "code": {"1"}}, nil); r.Header().Get("Location") != "/admin/anime/1?e=code" || !cat.anime[1].PosterKey.Valid {
		t.Fatal("постер удалён без кода")
	}
	if r := c.post("/admin/anime/1/poster/delete", url.Values{"_csrf": {tok}, "code": {"654321"}}, nil); r.Header().Get("Location") != "/admin/anime/1?ok=poster_deleted" || view.Cover(1, "one") == "/media/posters/"+key+".webp" {
		t.Fatal("удаление постера")
	}
	cat.posters = false
	if r := c.upload("/admin/anime/1/poster", tok, big); r.Header().Get("Location") != "/admin/anime/1?e=poster_off" {
		t.Fatal("выключенная загрузка")
	}
	got := strings.Join(cat.log, "\n")
	for _, w := range []string{"genre.create", "studio.create", "genre.update", "anime.terms", "anime.featured", "anime.relate", "anime.unrelate", "genre.delete", "anime.poster", "anime.poster_delete"} {
		if !strings.Contains(got, "owner "+w+" ") {
			t.Errorf("в журнале нет %s", w)
		}
	}
}

func TestUploadedPosterServing(t *testing.T) {
	up, legacy := t.TempDir(), t.TempDir()
	key := strings.Repeat("ab", 16)
	if err := os.WriteFile(filepath.Join(up, key+".jpg"), []byte("\xff\xd8\xffjpeg"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(up, "frieren.webp"), []byte("x"), 0o644)
	root, err := os.OpenRoot(up)
	if err != nil {
		t.Fatal(err)
	}
	d := deps()
	d.PostersDir, d.PosterUploads = legacy, root
	h := New(d)
	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, Adult(httptest.NewRequest(http.MethodGet, p, nil)))
		return w
	}
	if w := get("/media/posters/" + key + ".jpg"); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("постер: %d %v", w.Code, w.Header())
	}
	// Ещё не переведённый постер: запрос .webp отдаёт <ключ>.jpg как image/jpeg.
	if w := get("/media/posters/" + key + ".webp"); w.Code != 200 || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("откат на .jpg: %d %v", w.Code, w.Header())
	}
	wkey := strings.Repeat("cd", 16)
	if err := os.WriteFile(filepath.Join(up, wkey+".webp"), []byte("RIFF\x00\x00\x00\x00WEBP"), 0o644); err != nil {
		t.Fatal(err)
	}
	if w := get("/media/posters/" + wkey + ".webp"); w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" || w.Body.Len() != 12 {
		t.Fatalf("webp: %d %v", w.Code, w.Header())
	}
	if w := get("/media/posters/" + wkey + ".jpg"); w.Code != 404 {
		t.Fatalf("jpg вместо webp: %d", w.Code)
	}
	if w := get("/media/posters/frieren.webp"); w.Code != 404 {
		t.Fatalf("файл из каталога загрузок по чужому имени: %d", w.Code)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/media/posters/"+key+".jpg", nil))
	if w.Code == 200 {
		t.Fatal("постер без подтверждения возраста")
	}
}
