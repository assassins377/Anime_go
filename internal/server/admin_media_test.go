package server

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/manage"
)

// fakeAdminMedia — задачи в памяти: id задачи → состояние; эпизод 1 имеет исходник.
type fakeAdminMedia struct {
	jobs map[int64]string
	log  []string
}

func newFakeAdminMedia() *fakeAdminMedia {
	return &fakeAdminMedia{jobs: map[int64]string{7: "failed"}}
}

func (f *fakeAdminMedia) EpisodeSource(_ context.Context, ep int64) (db.AdminEpisodeSourceRow, error) {
	if ep != 1 {
		return db.AdminEpisodeSourceRow{}, manage.ErrNotFound
	}
	return db.AdminEpisodeSourceRow{ID: 3, SizeBytes: 3 << 30, Container: "mp4", JobID: 7, JobState: f.jobs[7], JobAttempts: 1, JobMaxAttempts: 3,
		JobError: pgtype.Text{String: "видео <не> декодируется", Valid: true}, CreatedAt: pgtype.Timestamptz{Time: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC), Valid: true},
		Probe: []byte(`{"format":"mp4","duration_s":1420.5,"width":1280,"height":720,"video_codec":"h264","fps":23.976,"audio_tracks":2,"audio_codecs":["aac"]}`)}, nil
}

func (f *fakeAdminMedia) MediaJobs(_ context.Context, onlyFailed bool) ([]db.AdminListMediaJobsRow, error) {
	if onlyFailed && f.jobs[7] != "failed" {
		return nil, nil
	}
	return []db.AdminListMediaJobsRow{{ID: 7, Kind: "probe", State: db.MediaJobState(f.jobs[7]), Attempts: 1, MaxAttempts: 3, EpisodeID: 1, EpisodeNumber: 2,
		AnimeID: 1, AnimeTitle: "Тайтл <b>", LastError: pgtype.Text{String: "ошибка", Valid: true}}}, nil
}

func (f *fakeAdminMedia) act(a manage.Actor, id int64, from []string, to, action string) (int64, error) {
	st, ok := f.jobs[id]
	if !ok {
		return 0, manage.ErrNotFound
	}
	for _, s := range from {
		if s == st {
			f.jobs[id] = to
			f.log = append(f.log, fmt.Sprintf("%s %s %d", a.Name, action, id))
			return 1, nil
		}
	}
	return 0, manage.ErrNoChange
}

func (f *fakeAdminMedia) RetryJob(_ context.Context, a manage.Actor, id int64) (int64, error) {
	return f.act(a, id, []string{"failed", "cancelled"}, "queued", "media.job_retry")
}

func (f *fakeAdminMedia) CancelJob(_ context.Context, a manage.Actor, id int64) (int64, error) {
	return f.act(a, id, []string{"queued", "processing"}, "cancelled", "media.job_cancel")
}

func TestAdminMediaPages(t *testing.T) {
	c, _, cat := adminIn(t)
	cat.eps[1] = &db.AdminGetEpisodeRow{ID: 1, AnimeID: 1, AnimeTitle: "Т", Number: 2, Status: db.ContentStatusDraft}
	cat.eps[2] = &db.AdminGetEpisodeRow{ID: 2, AnimeID: 1, AnimeTitle: "Т", Number: 3, Status: db.ContentStatusDraft}

	r := c.get("/admin/media")
	b := r.Body.String()
	if r.Code != 200 || !strings.Contains(b, `href="/admin/media" aria-current="page"`) || !strings.Contains(b, "Тайтл &lt;b&gt; — эпизод 2") ||
		!strings.Contains(b, `action="/admin/media/jobs/7/retry"`) || strings.Contains(b, "/admin/media/jobs/7/cancel") || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("/admin/media: %d\n%s", r.Code, b)
	}
	tok := csrfFrom(t, b)

	// Страница эпизода с исходником: сводка, ошибка экранирована, команда замены.
	ep := c.get("/admin/episodes/1").Body.String()
	for _, want := range []string{"Исходное видео", "MP4/MOV, 3.00 ГиБ", "1280×720 · h264 · 23.976 к/с · 0:23:40 · аудио: 2 (aac)",
		"видео &lt;не&gt; декодируется", "bin/admin media-import 1 /путь/к/файлу --replace", "попытка 1 из 3"} {
		if !strings.Contains(ep, want) {
			t.Errorf("страница эпизода: нет %q", want)
		}
	}
	// Без исходника — команда загрузки без --replace.
	if e2 := c.get("/admin/episodes/2").Body.String(); !strings.Contains(e2, "Исходного видео нет") || !strings.Contains(e2, "bin/admin media-import 2 /путь/к/файлу</code>") {
		t.Errorf("эпизод без исходника:\n%s", e2)
	}

	// Без CSRF — 403; повтор из страницы эпизода возвращает на эпизод.
	if r := c.post("/admin/media/jobs/7/retry", url.Values{}, nil); r.Code != http.StatusForbidden || c.media.jobs[7] != "failed" {
		t.Fatalf("без CSRF: %d %s", r.Code, c.media.jobs[7])
	}
	r = c.post("/admin/media/jobs/7/retry", url.Values{"_csrf": {tok}, "from": {"episode"}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/episodes/1?ok=job_retry" || c.media.jobs[7] != "queued" {
		t.Fatalf("повтор: %d %s %s", r.Code, r.Header().Get("Location"), c.media.jobs[7])
	}
	// Повтор активной — сообщение, состояние не меняется; отмена — со списка, возврат в список.
	if r := c.post("/admin/media/jobs/7/retry", url.Values{"_csrf": {tok}}, nil); r.Header().Get("Location") != "/admin/media?e=job_state" {
		t.Fatalf("повтор активной: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/media/jobs/7/cancel", url.Values{"_csrf": {tok}, "from": {"https://evil.example"}}, nil); r.Header().Get("Location") != "/admin/media?ok=job_cancel" || c.media.jobs[7] != "cancelled" {
		t.Fatalf("отмена: %s %s", r.Header().Get("Location"), c.media.jobs[7])
	}
	if r := c.post("/admin/media/jobs/999/cancel", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("нет задачи: %d", r.Code)
	}
	if r := c.post("/admin/media/jobs/x7/cancel", url.Values{"_csrf": {tok}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("неверный id: %d", r.Code)
	}
	if got := strings.Join(c.media.log, "|"); got != "owner media.job_retry 7|owner media.job_cancel 7" {
		t.Fatalf("журнал: %s", got)
	}

	// «Ошибки обработки» (L2): фильтр failed, повтор возвращает в раздел, CSRF обязателен.
	c.media.jobs[7] = "failed"
	r = c.get("/admin/media?state=failed")
	b = r.Body.String()
	if r.Code != 200 || !strings.Contains(b, "<h1>Ошибки обработки</h1>") || !strings.Contains(b, `href="/admin/media?state=failed" aria-current`) ||
		!strings.Contains(b, `name="from" value="failed"`) || !strings.Contains(b, `action="/admin/media/jobs/7/retry"`) {
		t.Fatalf("ошибки обработки: %d\n%s", r.Code, b)
	}
	if r := c.post("/admin/media/jobs/7/retry", url.Values{"from": {"failed"}}, nil); r.Code != http.StatusForbidden || c.media.jobs[7] != "failed" {
		t.Fatalf("повтор без CSRF: %d %s", r.Code, c.media.jobs[7])
	}
	if r := c.post("/admin/media/jobs/7/retry", url.Values{"_csrf": {tok}, "from": {"failed"}}, nil); r.Header().Get("Location") != "/admin/media?state=failed&ok=job_retry" || c.media.jobs[7] != "queued" {
		t.Fatalf("повтор из ошибок: %s %s", r.Header().Get("Location"), c.media.jobs[7])
	}
	if b := c.get("/admin/media?state=failed").Body.String(); !strings.Contains(b, "Ошибок нет.") {
		t.Fatalf("после повтора ошибки остались:\n%s", b)
	}
}

func TestAdminMediaRequiresMFA(t *testing.T) {
	c, _ := newAdminClient(t, true)
	if r := c.get("/admin/media"); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("без сессии: %d %s", r.Code, r.Header().Get("Location"))
	}
}

func TestAdminMediaOffWithoutDeps(t *testing.T) {
	d := deps()
	d.Admin = &fakeAdmin{sessions: map[string]bool{}}
	d.AdminCatalog = newFakeAdminCatalog()
	for _, rt := range New(d).Router().Routes() {
		if strings.HasPrefix(rt.Path, "/admin/media") {
			t.Errorf("без AdminMedia зарегистрирован %s %s", rt.Method, rt.Path)
		}
	}
}
