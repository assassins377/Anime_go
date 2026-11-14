package migtest

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/poster"
)

// TestAdminStage4AsAppRole: жанры, студии, связи, «Подборка», постер под goanime_app (ADR 0008).
func TestAdminStage4AsAppRole(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	dir := t.TempDir()
	store, err := poster.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := manage.Service{DB: app, Posters: store}
	who := manage.Actor{ID: 1, Name: "owner", IP: "192.0.2.1"}
	mk := func(slug string) int64 {
		id, err := svc.CreateAnime(ctx, who, manage.AnimeInput{Slug: slug, Title: slug, Kind: "tv", Year: "2020", AgeRating: "18+", ReleaseStatus: "completed"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b := mk("show-a"), mk("show-b")
	g, err := svc.CreateTerm(ctx, who, manage.Genre, "drama", "Драма", "")
	if err != nil {
		t.Fatalf("жанр: %v", err)
	}
	if _, err := svc.CreateTerm(ctx, who, manage.Genre, "drama", "x", ""); !errors.Is(err, manage.ErrConflict) {
		t.Fatalf("дубль: %v", err)
	}
	st, err := svc.CreateTerm(ctx, who, manage.Studio, "mappa", "MAPPA", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.RenameTerm(ctx, who, manage.Genre, g, "Драма 2", ""); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetTerms(ctx, who, a, []int64{g, g}, []int64{st}); err != nil {
		t.Fatalf("жанры тайтла: %v", err)
	}
	if err := svc.SetTerms(ctx, who, a, []int64{999999}, nil); err == nil {
		t.Fatal("несуществующий жанр")
	}
	if err := svc.DeleteTerm(ctx, who, manage.Genre, g); !errors.Is(err, manage.ErrInUse) {
		t.Fatalf("используемый жанр: %v", err)
	}
	if err := svc.AddRelation(ctx, who, a, "show-b", "sequel"); err != nil {
		t.Fatalf("связь: %v", err)
	}
	if err := svc.AddRelation(ctx, who, a, "show-b", "other"); !errors.Is(err, manage.ErrConflict) {
		t.Fatalf("дубль связи: %v", err)
	}
	if err := svc.AddRelation(ctx, who, a, "show-a", "other"); !errors.Is(err, manage.ErrSelf) {
		t.Fatalf("с собой: %v", err)
	}
	if err := svc.SetFeatured(ctx, who, a, 5); err != nil {
		t.Fatalf("подборка: %v", err)
	}
	if err := svc.SetFeatured(ctx, who, b, 5); !errors.Is(err, manage.ErrConflict) {
		t.Fatalf("занятая позиция: %v", err)
	}
	links, err := svc.AnimeLinks(ctx, a)
	if err != nil || len(links.Genres) != 1 || len(links.Studios) != 1 || len(links.Relations) != 1 {
		t.Fatalf("привязки: %+v %v", links, err)
	}
	if err := svc.DeleteRelation(ctx, who, a, b); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetTerms(ctx, who, a, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteTerm(ctx, who, manage.Genre, g); err != nil {
		t.Fatalf("удаление жанра: %v", err)
	}
	// Постер: новый файл, замена удаляет старый, удаление тайтла — тоже.
	var pb bytes.Buffer
	_ = png.Encode(&pb, image.NewRGBA(image.Rect(0, 0, 400, 600)))
	img, err := poster.Process(&pb)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := svc.SetPoster(ctx, who, a, img, pb.Len())
	if err != nil || r1.Slug != "show-a" {
		t.Fatalf("постер: %v", err)
	}
	r2, err := svc.SetPoster(ctx, who, a, img, pb.Len())
	if err != nil {
		t.Fatal(err)
	}
	files := func() []string {
		ents, _ := os.ReadDir(dir)
		var n []string
		for _, e := range ents {
			n = append(n, e.Name())
		}
		return n
	}
	if f := files(); len(f) != 1 || f[0] != r2.Key+".webp" {
		t.Fatalf("после замены: %v", f)
	}
	keys, err := svc.PosterKeys(ctx)
	if err != nil || keys["show-a"] != r2.Key {
		t.Fatalf("ключи: %v %v", keys, err)
	}
	if _, err := svc.SetPoster(ctx, who, 999999, img, 1); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("постер несуществующему: %v", err)
	}
	if f := files(); len(f) != 1 {
		t.Fatalf("файл остался после отката: %v", f)
	}
	if _, err := svc.DeletePoster(ctx, who, a); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeletePoster(ctx, who, a); !errors.Is(err, manage.ErrNoChange) {
		t.Fatal(err)
	}
	if _, err := svc.SetPoster(ctx, who, b, img, 1); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteAnime(ctx, who, b); err != nil {
		t.Fatal(err)
	}
	if f := files(); len(f) != 0 {
		t.Fatalf("файлы после удаления тайтла: %v", f)
	}
	log, _ := svc.Audit(ctx, 0)
	var acts []string
	for i := len(log) - 1; i >= 0; i-- {
		acts = append(acts, log[i].Action)
	}
	want := "anime.create anime.create genre.create studio.create genre.update anime.terms anime.relate anime.featured anime.unrelate anime.terms genre.delete anime.poster anime.poster anime.poster_delete anime.poster anime.delete"
	if got := strings.Join(acts, " "); got != want {
		t.Fatalf("журнал:\n%s\nждали:\n%s", got, want)
	}
	// Слаг и запись в чужие колонки недоступны.
	if _, err := app.Exec(ctx, `UPDATE anime SET slug = 'x' WHERE id = $1`, a); err == nil {
		t.Fatal("смена слага под рантайм-ролью")
	}
}

// TestAuditPurge: очистка журнала — только владелец, только с флагом транзакции и только записи старше 30 дней.
func TestAuditPurge(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if _, err := mig.Exec(ctx, `INSERT INTO admin_audit_log (at, actor, action) VALUES
		(now() - interval '400 days', 'old', 'auth.login'), (now() - interval '10 days', 'mid', 'auth.login'), (now(), 'new', 'auth.login')`); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		var n int
		_ = mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log`).Scan(&n)
		return n
	}
	// Без флага — отказ даже владельцу.
	if _, err := mig.Exec(ctx, `DELETE FROM admin_audit_log WHERE at < now() - interval '365 days'`); err == nil {
		t.Fatal("удаление без флага")
	}
	// Рантайм-роль с флагом — нет прав.
	tx, _ := app.Begin(ctx)
	_, _ = tx.Exec(ctx, `SELECT set_config('goanime.audit_purge', 'on', true)`)
	if _, err := tx.Exec(ctx, `DELETE FROM admin_audit_log`); err == nil {
		t.Fatal("рантайм-роль удалила журнал")
	}
	_ = tx.Rollback(ctx)
	// Владелец с флагом: свежие записи (< 30 дней) — отказ всей операции.
	tx, _ = mig.Begin(ctx)
	_, _ = tx.Exec(ctx, `SELECT set_config('goanime.audit_purge', 'on', true)`)
	if _, err := tx.Exec(ctx, `DELETE FROM admin_audit_log`); err == nil {
		t.Fatal("удалены свежие записи")
	}
	_ = tx.Rollback(ctx)
	// UPDATE и TRUNCATE с флагом — по-прежнему нет.
	tx, _ = mig.Begin(ctx)
	_, _ = tx.Exec(ctx, `SELECT set_config('goanime.audit_purge', 'on', true)`)
	if _, err := tx.Exec(ctx, `UPDATE admin_audit_log SET actor = 'x'`); err == nil {
		t.Fatal("UPDATE с флагом")
	}
	_ = tx.Rollback(ctx)
	tx, _ = mig.Begin(ctx)
	q := db.New(tx)
	if err := q.EnableAuditPurge(ctx); err != nil {
		t.Fatal(err)
	}
	n, err := q.PurgeAdminAudit(ctx, 365)
	if err != nil || n != 1 {
		t.Fatalf("очистка: %d %v", n, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if c := count(); c != 2 {
		t.Fatalf("осталось %d", c)
	}
	// Флаг действует только в своей транзакции.
	if _, err := mig.Exec(ctx, `DELETE FROM admin_audit_log`); err == nil {
		t.Fatal("флаг пережил транзакцию")
	}
}

// TestAdminCLIAudit: каждое действие bin/admin пишется в журнал с автором cli:<пользователь>, без секретов.
func TestAdminCLIAudit(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	mdsn := asRole(t, url, migratorRole)
	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester", "SUDO_USER=", "AUDIT_RETENTION_DAYS=400", "PATH=" + os.Getenv("PATH")}
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("admin %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	const pw = "correct horse battery staple"
	run(pw+"\n", "create", "cliuser")
	run(pw+"x\n", "passwd", "cliuser")
	run("", "disable", "cliuser")
	run("", "enable", "cliuser")
	run("", "revoke", "cliuser")
	run("", "totp-reset", "cliuser")
	if out := run("", "list"); !strings.Contains(out, "cliuser") || !strings.Contains(out, "passkeys=0") || !strings.Contains(out, "активных без ключа доступа: ") {
		t.Fatalf("list: %s", out)
	}
	run("", "cleanup")
	run("", "delete", "cliuser")
	if out := run("", "audit-purge"); !strings.Contains(out, "400") {
		t.Fatalf("audit-purge: %s", out)
	}
	cmd := exec.Command(bin, "enable", "nobody-here")
	cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}
	if err := cmd.Run(); err == nil {
		t.Fatal("несуществующая учётка")
	}
	cmd = exec.Command(bin, "audit-purge")
	cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "AUDIT_RETENTION_DAYS=5"}
	if err := cmd.Run(); err == nil {
		t.Fatal("срок меньше 30 дней принят")
	}
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	rows, err := mig.Query(ctx, `SELECT actor, action, details::text FROM admin_audit_log ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for rows.Next() {
		var actor, action, det string
		if err := rows.Scan(&actor, &action, &det); err != nil {
			t.Fatal(err)
		}
		if actor != "cli:tester" {
			t.Errorf("автор %q", actor)
		}
		if strings.Contains(det, "horse") || strings.Contains(det, "argon2") {
			t.Errorf("секрет в журнале: %s", det)
		}
		acts = append(acts, action)
	}
	// cleanup без удалённых строк не пишется; enable несуществующей — тоже.
	want := "admin.create admin.passwd admin.disable admin.enable admin.revoke admin.totp_reset admin.delete audit.purge"
	if got := strings.Join(acts, " "); got != want {
		t.Fatalf("журнал CLI:\n%s\nждали:\n%s", got, want)
	}
}

// TestAdminPostersGC — bin/admin posters-gc: удаляются только файлы без ссылки старше суток (и старые
// .tmp-), привязанный и свежий остаются; удаление попадает в журнал. commands работает без БД.
func TestAdminPostersGC(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	if out, err := exec.Command(bin, "commands").Output(); err != nil || !strings.Contains(string(out), "posters-gc\n") {
		t.Fatalf("commands: %v %q", err, out)
	}
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	used, orphan, fresh, tmp := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("c", 32), strings.Repeat("d", 32)
	if _, err := mig.Exec(ctx, `INSERT INTO anime (slug, title, kind, year, poster_key) VALUES ('gc-poster', 'x', 'tv', 2020, $1)`, used); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	old := time.Now().Add(-48 * time.Hour)
	for name, mt := range map[string]time.Time{used + ".jpg": old, orphan + ".jpg": old, fresh + ".jpg": time.Now(), ".tmp-" + tmp: old, "keep.txt": old} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	gc := func(env ...string) string {
		cmd := exec.Command(bin, "posters-gc")
		cmd.Env = append([]string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}, env...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("posters-gc: %v\n%s", err, out)
		}
		return string(out)
	}
	if out := gc(); !strings.Contains(out, "пропуск") {
		t.Fatalf("без каталога: %s", out)
	}
	if out := gc("APP_POSTER_UPLOAD_DIR=" + dir); !strings.Contains(out, ": 2") {
		t.Fatalf("posters-gc: %s", out)
	}
	for name, want := range map[string]bool{used + ".jpg": true, orphan + ".jpg": false, fresh + ".jpg": true, ".tmp-" + tmp: false, "keep.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: есть=%v, ждали %v", name, err == nil, want)
		}
	}
	gc("APP_POSTER_UPLOAD_DIR=" + dir) // повтор — нечего удалять, без записи
	var n int
	var det string
	if err := mig.QueryRow(ctx, `SELECT count(*), max(details::text) FROM admin_audit_log WHERE action = 'poster.gc' AND actor = 'cli:tester'`).Scan(&n, &det); err != nil || n != 1 || !strings.Contains(det, orphan) {
		t.Fatalf("журнал poster.gc: n=%d %s %v", n, det, err)
	}
}

// TestAdminPostersWebP — bin/admin posters-webp: старый <ключ>.jpg → новый <ключ>.webp, ключ в anime
// заменён, запись anime.poster_webp в журнале, .jpg удалён; повтор ничего не делает; битый .jpg —
// ошибка, ключ и файл остаются.
func TestAdminPostersWebP(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	dir := t.TempDir()
	good, bad := strings.Repeat("1", 32), strings.Repeat("2", 32)
	var j bytes.Buffer
	if err := jpeg.Encode(&j, image.NewRGBA(image.Rect(0, 0, 600, 900)), nil); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, good+".jpg"), j.Bytes(), 0o640)
	_ = os.WriteFile(filepath.Join(dir, bad+".jpg"), []byte("not a jpeg"), 0o640)
	if _, err := mig.Exec(ctx, `INSERT INTO anime (slug, title, kind, year, poster_key) VALUES ('webp-good','x','tv',2020,$1), ('webp-bad','y','tv',2020,$2)`, good, bad); err != nil {
		t.Fatal(err)
	}
	run := func() (string, error) {
		cmd := exec.Command(bin, "posters-webp")
		cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester", "APP_POSTER_UPLOAD_DIR=" + dir}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run(); err == nil || !strings.Contains(out, "переведено в WebP: 1, ошибок: 1") {
		t.Fatalf("первый запуск: %v\n%s", err, out)
	}
	var key, badKey string
	_ = mig.QueryRow(ctx, `SELECT poster_key FROM anime WHERE slug='webp-good'`).Scan(&key)
	_ = mig.QueryRow(ctx, `SELECT poster_key FROM anime WHERE slug='webp-bad'`).Scan(&badKey)
	if key == good || len(key) != 32 || badKey != bad {
		t.Fatalf("ключи: %s %s", key, badKey)
	}
	b, err := os.ReadFile(filepath.Join(dir, key+".webp"))
	if err != nil || string(b[8:12]) != "WEBP" {
		t.Fatalf("webp: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, good+".jpg")); err == nil {
		t.Fatal("старый .jpg не удалён")
	}
	if _, err := os.Stat(filepath.Join(dir, bad+".jpg")); err != nil {
		t.Fatal("битый .jpg удалён")
	}
	_ = os.Remove(filepath.Join(dir, bad+".jpg"))
	if out, err := run(); err != nil || !strings.Contains(out, "переведено в WebP: 0, ошибок: 0") {
		t.Fatalf("повтор: %v\n%s", err, out)
	}
	var n int
	var det string
	if err := mig.QueryRow(ctx, `SELECT count(*), max(details::text) FROM admin_audit_log WHERE action='anime.poster_webp' AND actor='cli:tester' AND object_type='anime'`).Scan(&n, &det); err != nil || n != 1 || !strings.Contains(det, key) || !strings.Contains(det, good) {
		t.Fatalf("журнал: %d %s %v", n, det, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("лишние файлы: %v", ents)
	}
}
