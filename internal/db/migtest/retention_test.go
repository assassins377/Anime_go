package migtest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/retention"
)

func buildAdmin(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "admin")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/admin").CombinedOutput(); err != nil {
		t.Fatalf("сборка: %v\n%s", err, out)
	}
	return bin
}

// TestAdminRetentionPurge — bin/admin retention-purge (ADR 0085): окончательно удаляются только
// мягко удалённые комментарии старше срока без ответов и без открытой жалобы, разобранные жалобы,
// закрытые обращения (с учётом свежего ответа), спам, рассмотренные апелляции закончившихся санкций.
// Открытое, свежее и действующее не трогается; --dry-run ничего не пишет; каждый запуск оставляет
// запись retention.purge; рантайм-роль читает её для метрик.
func TestAdminRetentionPurge(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := buildAdmin(t)
	if out, err := exec.Command(bin, "commands").Output(); err != nil || !strings.Contains(string(out), "retention-purge\n") {
		t.Fatalf("commands: %v %q", err, out)
	}
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	exec1 := func(sql string, args ...any) {
		t.Helper()
		if _, err := mig.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := mig.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}

	viewer := id(`INSERT INTO viewer_users (email, password_hash) VALUES ('ret@example.com', '$argon2id$x') RETURNING id`)
	staff := id(`INSERT INTO admin_users (username, password_hash) VALUES ('retstaff', '$argon2id$x') RETURNING id`)
	anime := id(`INSERT INTO anime (slug, title, kind, year) VALUES ('ret-test', 'Ret', 'tv', 2020) RETURNING id`)
	ep := id(`INSERT INTO episodes (anime_id, number) VALUES ($1, 1) RETURNING id`, anime)
	art := id(`INSERT INTO articles (slug, title, body) VALUES ('ret-article', 'Ret article', 'Body of the article') RETURNING id`)

	// Моменты передаются параметрами (SQL конкатенацией запрещён, R3); nil — NULL.
	ago := func(days int) *time.Time { d := time.Now().AddDate(0, 0, -days); return &d }
	ec := func(parent any, deletedAt *time.Time) int64 {
		t.Helper()
		return id(`INSERT INTO episode_comments (episode_id, viewer_id, parent_id, body, deleted_at) VALUES ($1, $2, $3, 'comment text', $4) RETURNING id`, ep, viewer, parent, deletedAt)
	}
	eOld := ec(nil, ago(40))
	eFresh := ec(nil, ago(10))
	eLive := ec(nil, nil)
	eOpen := ec(nil, ago(40))
	eResolved := ec(nil, ago(40))
	eParent := ec(nil, ago(40))
	eChild := ec(eParent, ago(40))
	eParent2 := ec(nil, ago(40))
	eLiveChild := ec(eParent2, nil)
	report := func(kind string, target int64, status string, handled *time.Time) int64 {
		t.Helper()
		return id(`INSERT INTO comment_reports (target_kind, target_id, reason, status, handled_at, created_at) VALUES ($1, $2, 'spam', $3, $4, $5) RETURNING id`, kind, target, status, handled, ago(400))
	}
	report("episode_comment", eOpen, "open", nil)
	report("episode_comment", eResolved, "resolved", ago(5))
	rOld := report("episode_comment", eFresh, "rejected", ago(400))
	rRecent := report("article_comment", 999999, "resolved", ago(10))
	rOpenOld := report("article_comment", 999998, "open", nil)

	aOld := id(`INSERT INTO article_comments (article_id, viewer_id, body, deleted_at) VALUES ($1, $2, 'article comment', $3) RETURNING id`, art, viewer, ago(40))
	aFresh := id(`INSERT INTO article_comments (article_id, viewer_id, body, deleted_at) VALUES ($1, $2, 'article comment', now()) RETURNING id`, art, viewer)
	// Больше размера пакета (RETENTION_BATCH=10): несколько пакетов подряд.
	exec1(`INSERT INTO article_comments (article_id, viewer_id, body, deleted_at) SELECT $1, $2, 'bulk comment', $3 FROM generate_series(1, 25)`, art, viewer, ago(40))

	fb := func(ref, state string, updated *time.Time) int64 {
		t.Helper()
		return id(`INSERT INTO feedback_messages (ref, category, subject, body, state, created_at, updated_at) VALUES ($1, 'question', 'Subject', 'Body of the message', $2, $3, $3) RETURNING id`, ref, state, updated)
	}
	fbClosedOld := fb("FB-AAAAAAA1", "closed", ago(400))
	fbClosedReply := fb("FB-AAAAAAA2", "closed", ago(400))
	fbClosedRecent := fb("FB-AAAAAAA3", "closed", ago(10))
	fbNew := fb("FB-AAAAAAA4", "new", ago(400))
	fbAnswered := fb("FB-AAAAAAA5", "answered", ago(400))
	fbSpamOld := fb("FB-AAAAAAA6", "spam", ago(40))
	fbSpamRecent := fb("FB-AAAAAAA7", "spam", ago(3))
	exec1(`INSERT INTO feedback_replies (feedback_id, author_id, body, created_at) VALUES ($1, $3, 'old reply', $4), ($2, $3, 'fresh reply', $5)`, fbClosedOld, fbClosedReply, staff, ago(400), ago(10))

	sanction := func(starts, ends, revoked *time.Time) int64 {
		t.Helper()
		return id(`INSERT INTO viewer_sanctions (viewer_id, kind, reason, starts_at, ends_at, revoked_at) VALUES ($1, 'comments', 'reason text', $2, $3, $4) RETURNING id`, viewer, starts, ends, revoked)
	}
	appeal := func(sanc int64, status string, decided *time.Time) int64 {
		t.Helper()
		return id(`INSERT INTO sanction_appeals (sanction_id, viewer_id, body, status, decided_at) VALUES ($1, $2, 'appeal text', $3, $4) RETURNING id`, sanc, viewer, status, decided)
	}
	sRevoked := sanction(ago(500), nil, ago(400))
	apRevoked := appeal(sRevoked, "rejected", ago(400))
	sActive := sanction(ago(500), nil, nil)
	apActive := appeal(sActive, "rejected", ago(400))
	sEndedOpen := sanction(ago(500), ago(400), nil)
	apOpen := appeal(sEndedOpen, "open", nil)
	sRecentEnd := sanction(ago(500), nil, ago(10))
	apRecentEnd := appeal(sRecentEnd, "approved", ago(400))
	sEndedAppr := sanction(ago(500), ago(400), nil)
	apEndedAppr := appeal(sEndedAppr, "approved", ago(380))

	// Один запрос на таблицу из закрытого набора (без конкатенации SQL).
	countSQL := map[string]string{
		"episode_comments":  `SELECT count(*) FROM episode_comments WHERE id = ANY($1)`,
		"article_comments":  `SELECT count(*) FROM article_comments WHERE id = ANY($1)`,
		"comment_reports":   `SELECT count(*) FROM comment_reports WHERE id = ANY($1)`,
		"feedback_messages": `SELECT count(*) FROM feedback_messages WHERE id = ANY($1)`,
		"sanction_appeals":  `SELECT count(*) FROM sanction_appeals WHERE id = ANY($1)`,
	}
	count := func(table string, ids ...int64) int {
		t.Helper()
		var n int
		if err := mig.QueryRow(ctx, countSQL[table], ids).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(wantOK bool, args []string, env ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"retention-purge"}, args...)...)
		cmd.Env = append([]string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester", "RETENTION_BATCH=10"}, env...)
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantOK {
			t.Fatalf("retention-purge %v: err=%v\n%s", args, err, out)
		}
		return string(out)
	}
	audits := func() int {
		t.Helper()
		return int(id(`SELECT count(*) FROM admin_audit_log WHERE action = 'retention.purge' AND actor = 'cli:tester'`))
	}

	// Неверное значение — отказ без записи в журнал.
	if out := run(false, nil, "RETENTION_COMMENT_DELETED_DAYS=3"); !strings.Contains(out, "RETENTION_COMMENT_DELETED_DAYS") || audits() != 0 {
		t.Fatalf("env: %s", out)
	}
	// --dry-run: счётчики первого прохода, ничего не удалено и не записано.
	out := run(true, []string{"--dry-run"})
	for _, w := range []string{"episode_comments=3", "article_comments=26", "comment_reports=1", "feedback_closed=1", "feedback_spam=1", "sanction_appeals=2"} {
		if !strings.Contains(out, w) {
			t.Errorf("dry-run: нет %q\n%s", w, out)
		}
	}
	if audits() != 0 || count("episode_comments", eOld, eParent, eChild) != 3 {
		t.Fatal("--dry-run изменил данные")
	}
	// Реальный запуск: ответ уходит раньше родителя, оба — в одном запуске.
	out = run(true, nil)
	for _, w := range []string{"episode_comments=4", "article_comments=26", "comment_reports=1", "feedback_closed=1", "feedback_spam=1", "sanction_appeals=2", "всего 35"} {
		if !strings.Contains(out, w) {
			t.Errorf("запуск: нет %q\n%s", w, out)
		}
	}
	if strings.Contains(out, "example.com") || strings.Contains(out, "comment text") {
		t.Fatalf("в выводе только счётчики: %s", out)
	}
	for name, c := range map[string][2]int{
		"удалены комментарии серий":  {count("episode_comments", eOld, eResolved, eParent, eChild), 0},
		"остались комментарии серий": {count("episode_comments", eFresh, eLive, eOpen, eParent2, eLiveChild), 5},
		"удалены комм. статей":       {count("article_comments", aOld), 0},
		"осталась свежая статья":     {count("article_comments", aFresh), 1},
		"удалена жалоба":             {count("comment_reports", rOld), 0},
		"остались жалобы":            {count("comment_reports", rRecent, rOpenOld), 2},
		"удалены обращения":          {count("feedback_messages", fbClosedOld, fbSpamOld), 0},
		"остались обращения":         {count("feedback_messages", fbClosedReply, fbClosedRecent, fbNew, fbAnswered, fbSpamRecent), 5},
		"удалены апелляции":          {count("sanction_appeals", apRevoked, apEndedAppr), 0},
		"остались апелляции":         {count("sanction_appeals", apActive, apOpen, apRecentEnd), 3},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %d, ждали %d", name, c[0], c[1])
		}
	}
	if n := id(`SELECT count(*) FROM viewer_sanctions`); n != 5 {
		t.Errorf("санкции не удаляются: %d", n)
	}
	if n := id(`SELECT count(*) FROM feedback_replies`); n != 1 {
		t.Errorf("ответы: каскад только закрытого старого, осталось %d", n)
	}
	if n := id(`SELECT parent_id FROM episode_comments WHERE id = $1`, eLiveChild); n != eParent2 {
		t.Errorf("ответ потерял родителя: %d", n)
	}
	if audits() != 1 {
		t.Fatalf("журнал retention.purge: %d", audits())
	}
	// Повторный запуск: нечего удалять, запись всё равно есть (метрики видят, что очистка жива).
	if out := run(true, nil); !strings.Contains(out, "всего 0") || audits() != 2 {
		t.Fatalf("повтор: %s audits=%d", out, audits())
	}
	// Запись журнала: счётчики и применённые сроки; рантайм-роль читает её для метрик.
	var det string
	if err := mig.QueryRow(ctx, `SELECT details::text FROM admin_audit_log WHERE action = 'retention.purge' ORDER BY id LIMIT 1`).Scan(&det); err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{`"episode_comments": 4`, `"article_comments": 26`, `"comment_deleted": 30`, `"appeal": 365`} {
		if !strings.Contains(det, w) {
			t.Errorf("детали журнала: нет %q в %s", w, det)
		}
	}
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	row, err := db.New(app).LastRetentionRun(ctx)
	if err != nil || time.Since(row.At.Time) > time.Minute {
		t.Fatalf("LastRetentionRun: %v %v", row, err)
	}
	if res, err := retention.ParseDetails(row.Details); err != nil || res.Total() != 0 {
		t.Fatalf("последняя запись — повторный запуск (нули): %v %v", res, err)
	}
	// Рантайм-роль не может удалять: удаление — только bin/admin.
	if _, err := app.Exec(ctx, `DELETE FROM comment_reports`); err == nil {
		t.Fatal("goanime_app не должен удалять жалобы")
	}
}

// TestAdminAvatarsOrphanGC — avatars-gc (ADR 0085): файл в корне без ссылки старше суток удаляется,
// файл со ссылкой (одобренный или заявка), симлинк и чужие имена остаются; до истечения суток (ctime)
// не удаляется ничего; --dry-run ничего не удаляет; журнал viewer.avatar_gc — только когда что-то
// удалили, без имён в stdout. Возраст сдвигается AVATAR_GC_TEST_CLOCK_SHIFT: ctime в прошлое не вернуть.
func TestAdminAvatarsOrphanGC(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := buildAdmin(t)
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	k := func(c string) string { return strings.Repeat(c, 32) }
	approved, pending, orphan, fresh, tmp, symKey := k("a"), k("b"), k("c"), k("d"), k("e"), k("f")
	if _, err := mig.Exec(ctx, `INSERT INTO viewer_users (email, password_hash, avatar_key, avatar_pending_key, avatar_pending_at)
		VALUES ('av-gc@example.com', '$argon2id$x', $1, $2, now())`, approved, pending); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	old, now := time.Now().Add(-48*time.Hour), time.Now()
	write := func(name string, mt time.Time) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte("img"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	write(approved+".webp", old)
	write(pending+".webp", old) // ключ заявки в корне — тоже «используется»
	write(orphan+".webp", old)
	write(fresh+".webp", now)
	write(".tmp-"+tmp, old)
	write("keep.txt", old)
	target := filepath.Join(t.TempDir(), "outside.webp")
	if err := os.WriteFile(target, []byte("secret"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, symKey+".webp")); err != nil {
		t.Fatal(err)
	}
	gc := func(shift string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"avatars-gc"}, args...)...)
		cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester", "APP_AVATAR_UPLOAD_DIR=" + root}
		if shift != "" {
			cmd.Env = append(cmd.Env, "AVATAR_GC_TEST_CLOCK_SHIFT="+shift)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("avatars-gc %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	exists := func(name string) bool { _, err := os.Lstat(filepath.Join(root, name)); return err == nil }
	audits := func() int {
		var n int
		if err := mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action = 'viewer.avatar_gc' AND actor = 'cli:tester'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	all := []string{approved + ".webp", pending + ".webp", orphan + ".webp", fresh + ".webp", ".tmp-" + tmp, "keep.txt", symKey + ".webp"}

	// Сразу после записи у всех файлов ctime свежий (даже при старом mtime) — не удаляется ничего.
	if out := gc("", "--dry-run"); !strings.Contains(out, "к удалению файлов без учётки: 0") {
		t.Fatalf("dry-run без сдвига: %s", out)
	}
	if out := gc(""); !strings.Contains(out, "удалено файлов без учётки (старше 24h0m0s): 0") || audits() != 0 {
		t.Fatalf("без сдвига: %s", out)
	}
	for _, n := range all {
		if !exists(n) {
			t.Fatalf("%s удалён до истечения суток", n)
		}
	}
	// Через 25 часов: --dry-run ничего не удаляет.
	if out := gc("25h", "--dry-run"); !strings.Contains(out, "к удалению файлов без учётки: 3") || !exists(orphan+".webp") {
		t.Fatalf("dry-run: %s", out)
	}
	out := gc("25h")
	if !strings.Contains(out, "удалено файлов без учётки (старше 24h0m0s): 3") {
		t.Fatalf("ждали 3 удаления (без ссылки: корневой, свежий-по-mtime, .tmp-): %s", out)
	}
	if strings.Contains(out, orphan) || strings.Contains(out, "example.com") {
		t.Fatalf("в выводе не должно быть имён файлов и почты: %s", out)
	}
	for name, keep := range map[string]bool{
		approved + ".webp": true, pending + ".webp": true, orphan + ".webp": false, fresh + ".webp": false,
		".tmp-" + tmp: false, "keep.txt": true, symKey + ".webp": true,
	} {
		if exists(name) != keep {
			t.Errorf("%s: есть=%v, ждали %v", name, exists(name), keep)
		}
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "secret" {
		t.Fatalf("цель симлинка: %q %v", b, err)
	}
	gc("25h") // повтор: нечего удалять, без второй записи
	var det string
	if err := mig.QueryRow(ctx, `SELECT max(details::text) FROM admin_audit_log WHERE action = 'viewer.avatar_gc' AND actor = 'cli:tester'`).Scan(&det); err != nil || audits() != 1 {
		t.Fatalf("журнал viewer.avatar_gc: n=%d %s %v", audits(), det, err)
	}
	if !strings.Contains(det, orphan) || !strings.Contains(det, `"deleted": 3`) {
		t.Fatalf("детали журнала: %s", det)
	}
	// Учётка удалена — одобренный файл и файл заявки становятся осиротевшими и уходят.
	if _, err := mig.Exec(ctx, `DELETE FROM viewer_users`); err != nil {
		t.Fatal(err)
	}
	gc("25h")
	if exists(approved+".webp") || exists(pending+".webp") || !exists("keep.txt") || !exists(symKey+".webp") {
		t.Fatal("после удаления учётки файлы без ссылки должны уйти, чужие имена и симлинк — остаться")
	}
	// Некорректный сдвиг — отказ.
	cmd := exec.Command(bin, "avatars-gc")
	cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "APP_AVATAR_UPLOAD_DIR=" + root, "AVATAR_GC_TEST_CLOCK_SHIFT=-1h"}
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("отрицательный сдвиг принят: %s", out)
	}
}
