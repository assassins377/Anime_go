package migtest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/mediajob"
	"goanime/internal/mediasrc"
)

// fakeVideo — файл ≥ 1 МиБ с сигнатурой MP4 (для очереди содержимое не важно).
func fakeVideo(t *testing.T) string {
	t.Helper()
	b := make([]byte, mediasrc.MinBytes+10)
	copy(b, "\x00\x00\x00\x18ftypisom")
	p := filepath.Join(t.TempDir(), "in.mp4")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

type mediaEnv struct {
	ctx     context.Context
	owner   *pgxpool.Pool // суперпользователь: правка времени для тестов
	cli     manage.Service
	app     manage.Service
	worker  *pgxpool.Pool
	store   *mediasrc.Store
	episode int64
}

func newMediaEnv(t *testing.T) mediaEnv {
	t.Helper()
	ctx := context.Background()
	url := migratedAsOwner(t)
	pools := map[string]*pgxpool.Pool{}
	for _, r := range []string{"", migratorRole, appRole, workerRole} {
		u := url
		if r != "" {
			u = asRole(t, url, r)
		}
		p, err := pgxpool.New(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		pools[r] = p
	}
	if _, err := pools[migratorRole].Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	store, err := mediasrc.Open(filepath.Join(t.TempDir(), "sources"), -1)
	if err != nil {
		t.Fatal(err)
	}
	var ep int64
	if err := pools[""].QueryRow(ctx, `SELECT min(id) FROM episodes`).Scan(&ep); err != nil {
		t.Fatal(err)
	}
	return mediaEnv{ctx: ctx, owner: pools[""], cli: manage.Service{DB: pools[migratorRole], Media: store},
		app: manage.Service{DB: pools[appRole]}, worker: pools[workerRole], store: store, episode: ep}
}

func (m mediaEnv) queue(name string) mediajob.Queue {
	return mediajob.Queue{Q: db.New(m.worker), Worker: name}
}

func (m mediaEnv) state(t *testing.T, id int64) (state string, attempts int) {
	t.Helper()
	if err := m.owner.QueryRow(m.ctx, `SELECT state::text, attempts FROM media_jobs WHERE id = $1`, id).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	return
}

var cli = manage.Actor{Name: "cli:test"}

// TestMediaImportAndQueue — полный путь: импорт (bin/admin) → захват воркером → аренда → завершение;
// отмена из админки прерывает воркер; повтор; замена исходника.
func TestMediaImportAndQueue(t *testing.T) {
	m := newMediaEnv(t)
	ctx := m.ctx
	src := fakeVideo(t)
	res, err := m.cli.ImportSource(ctx, cli, m.episode, src, false, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatalf("импорт: %v", err)
	}
	if res.Container != mediasrc.MP4 || res.Size != mediasrc.MinBytes+10 {
		t.Fatalf("результат импорта: %+v", res)
	}
	if fi, err := os.Stat(filepath.Join(m.store.Dir, res.Key)); err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("файл исходника: %v %v", fi, err)
	}
	if _, err := m.cli.ImportSource(ctx, cli, m.episode, src, false, mediasrc.DefaultBytes); !errors.Is(err, manage.ErrHasSource) {
		t.Fatalf("повторный импорт без --replace: %v", err)
	}
	if n := countFiles(t, m.store.Dir); n != 1 {
		t.Fatalf("после отказа файлов %d, ожидался 1", n)
	}
	var audits int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action = 'media.import' AND object_id = $1`, m.episode).Scan(&audits); err != nil || audits != 1 {
		t.Fatalf("журнал импорта: %d %v", audits, err)
	}

	// Два воркера одновременно: задачу получает ровно один.
	var wg sync.WaitGroup
	got := make(chan *mediajob.Job, 2)
	for _, w := range []string{"w1", "w2"} {
		wg.Add(1)
		go func(w string) {
			defer wg.Done()
			j, _, err := m.queue(w).Claim(ctx)
			if err != nil {
				t.Error(err)
			}
			got <- j
		}(w)
	}
	wg.Wait()
	close(got)
	var job *mediajob.Job
	for j := range got {
		if j != nil {
			if job != nil {
				t.Fatal("задачу захватили оба воркера")
			}
			job = j
		}
	}
	if job == nil || job.ID != res.JobID || job.Attempt != 1 || job.Kind != "probe" {
		t.Fatalf("захват: %+v", job)
	}
	var owner string
	_ = m.owner.QueryRow(ctx, `SELECT locked_by FROM media_jobs WHERE id = $1`, job.ID).Scan(&owner)
	mine, other := m.queue(owner), m.queue(map[string]string{"w1": "w2", "w2": "w1"}[owner])
	if err := mine.Extend(ctx, job.ID); err != nil {
		t.Fatalf("продление: %v", err)
	}
	if err := other.Extend(ctx, job.ID); !errors.Is(err, mediajob.ErrLost) {
		t.Fatalf("чужое продление: %v", err)
	}
	if err := other.Succeed(ctx, job.ID); !errors.Is(err, mediajob.ErrLost) {
		t.Fatalf("чужое завершение: %v", err)
	}
	src2, err := db.New(m.worker).WorkerGetSource(ctx, job.SourceID)
	if err != nil || src2.StorageKey != res.Key {
		t.Fatalf("исходник под ролью воркера: %+v %v", src2, err)
	}

	// Отмена из админки: продление у воркера → ErrLost; повторная отмена — без изменений.
	if _, err := m.app.CancelJob(ctx, manage.Actor{ID: 1, Name: "owner"}, job.ID); err != nil {
		t.Fatalf("отмена: %v", err)
	}
	if err := mine.Extend(ctx, job.ID); !errors.Is(err, mediajob.ErrLost) {
		t.Fatalf("продление отменённой: %v", err)
	}
	if _, err := m.app.CancelJob(ctx, manage.Actor{ID: 1, Name: "owner"}, job.ID); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повторная отмена: %v", err)
	}
	// Повтор: снова queued, попытки с нуля; второй повтор — без изменений.
	if _, err := m.app.RetryJob(ctx, manage.Actor{ID: 1, Name: "owner"}, job.ID); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if st, at := m.state(t, job.ID); st != "queued" || at != 0 {
		t.Fatalf("после повтора: %s %d", st, at)
	}
	if _, err := m.app.RetryJob(ctx, manage.Actor{ID: 1, Name: "owner"}, job.ID); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повтор активной: %v", err)
	}
	j2, _, err := mine.Claim(ctx)
	if err != nil || j2 == nil || j2.ID != job.ID {
		t.Fatalf("захват после повтора: %+v %v", j2, err)
	}
	if _, err := db.New(m.worker).WorkerSetProbe(ctx, db.WorkerSetProbeParams{ID: j2.SourceID, Probe: []byte(`{"duration_s":1}`)}); err != nil {
		t.Fatal(err)
	}
	if err := mine.Succeed(ctx, j2.ID); err != nil {
		t.Fatalf("завершение: %v", err)
	}
	if st, _ := m.state(t, job.ID); st != "succeeded" {
		t.Fatalf("состояние: %s", st)
	}
	es, err := m.app.EpisodeSource(ctx, m.episode)
	if err != nil || es.JobState != "succeeded" || string(es.Probe) != `{"duration_s": 1}` {
		t.Fatalf("исходник в админке: %+v %v", es, err)
	}
	jobs, err := m.app.MediaJobs(ctx, false)
	if err != nil || len(jobs) != 1 || jobs[0].EpisodeID != m.episode {
		t.Fatalf("список задач: %+v %v", jobs, err)
	}

	// Замена: прежняя строка и задачи удалены каскадом, прежний файл удалён, новая задача в очереди.
	res2, err := m.cli.ImportSource(ctx, cli, m.episode, src, true, mediasrc.DefaultBytes)
	if err != nil || !res2.Replaced {
		t.Fatalf("замена: %+v %v", res2, err)
	}
	if _, err := os.Stat(filepath.Join(m.store.Dir, res.Key)); !os.IsNotExist(err) {
		t.Fatalf("прежний файл не удалён: %v", err)
	}
	var jobsLeft int
	_ = m.owner.QueryRow(ctx, `SELECT count(*) FROM media_jobs`).Scan(&jobsLeft)
	if jobsLeft != 1 {
		t.Fatalf("задач после замены: %d", jobsLeft)
	}
	// Несуществующий эпизод, слишком большой и не-видео файл.
	if _, err := m.cli.ImportSource(ctx, cli, 999999, src, false, mediasrc.DefaultBytes); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("нет эпизода: %v", err)
	}
	if _, err := m.cli.ImportSource(ctx, cli, m.episode, src, true, mediasrc.MinBytes); !errors.Is(err, mediasrc.ErrSize) {
		t.Fatalf("размер: %v", err)
	}
	txt := filepath.Join(t.TempDir(), "x.mp4")
	_ = os.WriteFile(txt, make([]byte, mediasrc.MinBytes+1), 0o600)
	if _, err := m.cli.ImportSource(ctx, cli, m.episode, txt, true, mediasrc.DefaultBytes); !errors.Is(err, mediasrc.ErrFormat) {
		t.Fatalf("не видео: %v", err)
	}
	if n := countFiles(t, m.store.Dir); n != 1 {
		t.Fatalf("после отказов файлов %d, ожидался 1", n)
	}
}

// TestMediaQueueRetryAndLease — backoff, окончательная ошибка, истёкшая аренда.
func TestMediaQueueRetryAndLease(t *testing.T) {
	m := newMediaEnv(t)
	ctx := m.ctx
	res, err := m.cli.ImportSource(ctx, cli, m.episode, fakeVideo(t), false, mediasrc.DefaultBytes)
	if err != nil {
		t.Fatal(err)
	}
	q := m.queue("w1")
	j, _, err := q.Claim(ctx)
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	// Временная ошибка: снова queued, но не раньше backoff.
	retry, err := q.Fail(ctx, j, errors.New("/secret/path: i/o error"))
	if err != nil || !retry {
		t.Fatalf("временная ошибка: %v %v", retry, err)
	}
	var lastErr string
	var wait float64
	_ = m.owner.QueryRow(ctx, `SELECT last_error, extract(epoch FROM run_after - now()) FROM media_jobs WHERE id = $1`, j.ID).Scan(&lastErr, &wait)
	if lastErr == "" || wait < 25 || wait > 35 || strings.Contains(lastErr, "/secret") {
		t.Fatalf("backoff/ошибка: %q через %.0f с", lastErr, wait)
	}
	if j2, _, _ := q.Claim(ctx); j2 != nil {
		t.Fatal("задача взята до истечения backoff")
	}
	_, _ = m.owner.Exec(ctx, `UPDATE media_jobs SET run_after = now() WHERE id = $1`, j.ID)
	j, _, _ = q.Claim(ctx)
	if j == nil || j.Attempt != 2 {
		t.Fatalf("вторая попытка: %+v", j)
	}
	// Ошибка входных данных — сразу failed, текст сохраняется.
	if retry, err := q.Fail(ctx, j, mediajob.Permanent{Msg: "нет видеопотока"}); err != nil || retry {
		t.Fatalf("permanent: %v %v", retry, err)
	}
	if st, _ := m.state(t, j.ID); st != "failed" {
		t.Fatalf("после permanent: %s", st)
	}
	_ = m.owner.QueryRow(ctx, `SELECT last_error FROM media_jobs WHERE id = $1`, j.ID).Scan(&lastErr)
	if lastErr != "нет видеопотока" {
		t.Fatalf("last_error: %q", lastErr)
	}

	// Зависший воркер: аренда истекла — задачу берёт другой (попытка +1); на последней попытке — failed.
	if _, err := m.app.RetryJob(ctx, manage.Actor{ID: 1, Name: "owner"}, res.JobID); err != nil {
		t.Fatal(err)
	}
	j, _, _ = q.Claim(ctx)
	_, _ = m.owner.Exec(ctx, `UPDATE media_jobs SET locked_until = now() - interval '1 second' WHERE id = $1`, j.ID)
	j2, expired, err := m.queue("w2").Claim(ctx)
	if err != nil || j2 == nil || j2.ID != j.ID || j2.Attempt != 2 || len(expired) != 0 {
		t.Fatalf("перехват после аренды: %+v %v %v", j2, expired, err)
	}
	if err := q.Succeed(ctx, j.ID); !errors.Is(err, mediajob.ErrLost) {
		t.Fatalf("старый воркер завершил перехваченную: %v", err)
	}
	_, _ = m.owner.Exec(ctx, `UPDATE media_jobs SET locked_until = now() - interval '1 second', attempts = max_attempts WHERE id = $1`, j.ID)
	j3, expired, err := q.Claim(ctx)
	if err != nil || j3 != nil || len(expired) != 1 || expired[0] != j.ID {
		t.Fatalf("истёкшая на последней попытке: %+v %v %v", j3, expired, err)
	}
	if st, _ := m.state(t, j.ID); st != "failed" {
		t.Fatalf("после истечения: %s", st)
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

// TestAdminCLIMediaImport — bin/admin media-import: загрузка, отказ без --replace, замена, журнал «cli:».
func TestAdminCLIMediaImport(t *testing.T) {
	m := newMediaEnv(t)
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	mdsn := asRole(t, m.owner.Config().ConnString(), migratorRole)
	media := filepath.Dir(m.store.Dir)
	run := func(wantOK bool, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester", "APP_MEDIA_DIR=" + media, "MEDIA_GROUP=", "PATH=" + os.Getenv("PATH")}
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantOK {
			t.Fatalf("admin %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	src := fakeVideo(t)
	ep := strconv.FormatInt(m.episode, 10)
	if out := run(true, "media-import", ep, src); !strings.Contains(out, "задача проверки") {
		t.Fatalf("вывод: %s", out)
	}
	if out := run(false, "media-import", ep, src); !strings.Contains(out, "--replace") {
		t.Fatalf("без --replace: %s", out)
	}
	if out := run(true, "media-import", ep, src, "--replace"); !strings.Contains(out, "заменено") {
		t.Fatalf("замена: %s", out)
	}
	run(false, "media-import", "0", src)
	run(false, "media-import", "999999", src)
	run(false, "media-import", ep, filepath.Join(t.TempDir(), "нет-файла"))
	var actor string
	var n int
	if err := m.owner.QueryRow(m.ctx, `SELECT min(actor), count(*) FROM admin_audit_log WHERE action = 'media.import'`).Scan(&actor, &n); err != nil || actor != "cli:tester" || n != 2 {
		t.Fatalf("журнал: %q %d %v", actor, n, err)
	}
	if c := countFiles(t, m.store.Dir); c != 1 {
		t.Fatalf("файлов в хранилище: %d", c)
	}
	if out := run(true, "commands"); !strings.Contains(out, "media-import") {
		t.Fatalf("commands: %s", out)
	}
}
