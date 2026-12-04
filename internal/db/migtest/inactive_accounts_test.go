package migtest

import (
	"context"
	"crypto/sha256"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/inactive"
	"goanime/internal/mail"
	"goanime/internal/retention"
)

// failingSender — тестовый отправитель: реальной почты нет; адреса с «fail» получают ошибку SMTP.
type failingSender struct {
	mu   sync.Mutex
	sent []mail.Message
}

func (f *failingSender) Send(_ context.Context, m mail.Message) error {
	if strings.Contains(m.To, "fail") {
		return errors.New("smtp: 550 mailbox unavailable")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

func (f *failingSender) to() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.sent {
		out = append(out, m.To)
	}
	return out
}

// TestAdminRetentionInactiveAccounts — ADR 0086 целиком: постановка писем (только неактивные дольше
// срока − предупреждение, не заблокированные, без запрета входа), отправка воркером под рантайм-ролью
// (тестовый отправитель), отмена входом до отправки, сбой отправки (учётка не удаляется), идемпотентность
// (повторно не ставится и не шлётся), удаление только через срок после отправленного письма, каскад
// личных данных, обезличивание комментариев и обращений, персонал не затрагивается, вход сбрасывает
// предупреждение (триггер на сессиях).
func TestAdminRetentionInactiveAccounts(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	bin := buildAdmin(t)
	mdsn := asRole(t, url, migratorRole)
	mig, err := pgxpool.New(ctx, mdsn)
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := mig.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	exec1 := func(sql string, args ...any) {
		t.Helper()
		if _, err := mig.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	ago := func(days int) time.Time { return time.Now().AddDate(0, 0, -days) }
	viewer := func(email string) int64 {
		t.Helper()
		return id(`INSERT INTO viewer_users (email, password_hash) VALUES ($1, '$argon2id$x') RETURNING id`, email)
	}
	// Сессия под рантайм-ролью — как при входе; триггер обновляет last_active_at.
	session := func(uid int64, tag string) {
		t.Helper()
		h := sha256.Sum256([]byte(tag))
		if _, err := app.Exec(ctx, `INSERT INTO viewer_sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '30 days')`, h[:], uid); err != nil {
			t.Fatal(err)
		}
	}
	setActivity := func(uid int64, last time.Time, warned *time.Time) {
		t.Helper()
		exec1(`UPDATE viewer_users SET last_active_at = $2, inactive_warned_at = $3 WHERE id = $1`, uid, last, warned)
	}
	ptr := func(t time.Time) *time.Time { return &t }

	staff := id(`INSERT INTO admin_users (username, password_hash) VALUES ('oldstaff', '$argon2id$x') RETURNING id`)
	exec1(`UPDATE admin_users SET created_at = now() - interval '3000 days' WHERE id = $1`, staff)
	anime := id(`INSERT INTO anime (slug, title, kind, year) VALUES ('inactive-test', 'Inactive', 'tv', 2020) RETURNING id`)
	ep := id(`INSERT INTO episodes (anime_id, number) VALUES ($1, 1) RETURNING id`, anime)

	vOld := viewer("old@example.com")           // 800 суток → письмо
	vWarnable := viewer("warnable@example.com") // 710 суток → письмо (удалять ещё рано)
	vRecent := viewer("recent@example.com")     // 100 суток → ничего
	vDisabled := viewer("disabled@example.com") // заблокирован → ничего
	vBanned := viewer("banned@example.com")     // запрет входа → ничего
	vReady := viewer("ready@example.com")       // письмо 40 суток назад → удалить
	vFresh := viewer("fresh@example.com")       // письмо 10 суток назад → рано
	vBack := viewer("back@example.com")         // письмо 40 суток назад, затем вход → не удалять
	vCancel := viewer("cancel@example.com")     // в очереди, вход до отправки → письмо отменено
	vFail := viewer("fail@example.com")         // отправка не удаётся → не удалять

	// Личные данные удаляемой учётки — проверка каскада и обезличивания.
	session(vReady, "ready-session")
	exec1(`INSERT INTO viewer_watch_progress (user_id, episode_id, position_sec, duration_sec) VALUES ($1, $2, 10, 100)`, vReady, ep)
	exec1(`INSERT INTO viewer_favorites (viewer_id, anime_id) VALUES ($1, $2)`, vReady, anime)
	exec1(`INSERT INTO viewer_watchlist (viewer_id, anime_id) VALUES ($1, $2)`, vReady, anime)
	exec1(`INSERT INTO anime_follows (viewer_id, anime_id) VALUES ($1, $2)`, vReady, anime)
	exec1(`INSERT INTO anime_ratings (user_id, anime_id, score) VALUES ($1, $2, 4)`, vReady, anime)
	exec1(`UPDATE viewer_users SET avatar_key = $2 WHERE id = $1`, vReady, strings.Repeat("a", 32))
	comment := id(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, $2, 'old comment') RETURNING id`, ep, vReady)
	fb := id(`INSERT INTO feedback_messages (ref, category, subject, body, viewer_id) VALUES ('FB-BBBBBBB1', 'question', 'Subject', 'Body of the message', $1) RETURNING id`, vReady)
	sanc := id(`INSERT INTO viewer_sanctions (viewer_id, kind, reason, starts_at, ends_at) VALUES ($1, 'comments', 'reason text', $2, $3) RETURNING id`, vReady, ago(900), ago(850))
	exec1(`INSERT INTO viewer_sanctions (viewer_id, kind, reason) VALUES ($1, 'login', 'banned for good')`, vBanned)
	exec1(`UPDATE viewer_users SET disabled = true WHERE id = $1`, vDisabled)

	setActivity(vOld, ago(800), nil)
	setActivity(vWarnable, ago(710), nil)
	setActivity(vRecent, ago(100), nil)
	setActivity(vDisabled, ago(800), nil)
	setActivity(vBanned, ago(800), nil)
	setActivity(vReady, ago(800), ptr(ago(40)))
	setActivity(vFresh, ago(800), ptr(ago(10)))
	setActivity(vBack, ago(800), ptr(ago(40)))
	setActivity(vCancel, ago(800), nil)
	setActivity(vFail, ago(800), nil)
	// Вход возвращённого пользователя: триггер сбрасывает предупреждение и обновляет активность.
	session(vBack, "back-session")

	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append([]string{"retention-purge"}, args...)...)
		cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("retention-purge %v: %v\n%s", args, err, out)
		}
		if strings.Contains(string(out), "example.com") {
			t.Fatalf("адреса в выводе: %s", out)
		}
		return string(out)
	}
	exists := func(uid int64) bool {
		return id(`SELECT count(*) FROM viewer_users WHERE id = $1`, uid) == 1
	}
	jobs := func(state string) int64 {
		return id(`SELECT count(*) FROM inactive_account_warnings WHERE state = $1`, state)
	}

	if out := run("--dry-run"); !strings.Contains(out, "inactive_accounts=1 inactive_warnings=4") || jobs("queued") != 0 || !exists(vReady) {
		t.Fatalf("dry-run: %s", out)
	}
	out := run()
	if !strings.Contains(out, "inactive_accounts=1 inactive_warnings=4") || !strings.Contains(out, "(всего 1)") {
		t.Fatalf("первый запуск: %s", out)
	}
	// Удалена только vReady; персонал на месте.
	for uid, keep := range map[int64]bool{vOld: true, vWarnable: true, vRecent: true, vDisabled: true, vBanned: true, vReady: false, vFresh: true, vBack: true, vCancel: true, vFail: true} {
		if exists(uid) != keep {
			t.Errorf("учётка %d: есть=%v, ждали %v", uid, exists(uid), keep)
		}
	}
	if id(`SELECT count(*) FROM admin_users WHERE id = $1`, staff) != 1 {
		t.Fatal("персонал удалён")
	}
	// Каскад и обезличивание.
	for _, q := range []string{
		`SELECT count(*) FROM viewer_sessions WHERE user_id = $1`, `SELECT count(*) FROM viewer_watch_progress WHERE user_id = $1`,
		`SELECT count(*) FROM viewer_favorites WHERE viewer_id = $1`, `SELECT count(*) FROM viewer_watchlist WHERE viewer_id = $1`,
		`SELECT count(*) FROM anime_follows WHERE viewer_id = $1`, `SELECT count(*) FROM anime_ratings WHERE user_id = $1`,
		`SELECT count(*) FROM viewer_sanctions WHERE viewer_id = $1`, `SELECT count(*) FROM inactive_account_warnings WHERE viewer_id = $1`,
	} {
		if n := id(q, vReady); n != 0 {
			t.Errorf("%s: осталось %d", q, n)
		}
	}
	if id(`SELECT count(*) FROM viewer_sanctions WHERE id = $1`, sanc) != 0 {
		t.Error("санкция удалённой учётки должна уйти каскадом")
	}
	if id(`SELECT count(*) FROM episode_comments WHERE id = $1 AND viewer_id IS NULL`, comment) != 1 {
		t.Error("комментарий должен остаться без привязки к учётке")
	}
	if id(`SELECT count(*) FROM feedback_messages WHERE id = $1 AND viewer_id IS NULL`, fb) != 1 {
		t.Error("обращение должно остаться без привязки к учётке")
	}

	// Вход до отправки отменяет письмо.
	session(vCancel, "cancel-session")
	sender := &failingSender{}
	w := &inactive.Service{DB: app, Mail: sender, BaseURL: "https://example.test", MinInterval: time.Nanosecond, Sleep: func(time.Duration) {}}
	drain := func() {
		t.Helper()
		for i := 0; i < 50; i++ {
			did, err := w.ProcessOne(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !did {
				return
			}
		}
		t.Fatal("очередь не опустела")
	}
	drain()
	// Повторные попытки для сбойного адреса — до исчерпания.
	for i := 0; i < inactive.MaxAttempts+1; i++ {
		exec1(`UPDATE inactive_account_warnings SET run_after = now() WHERE state = 'queued'`)
		drain()
	}
	got := sender.to()
	if len(got) != 2 || !strings.Contains(strings.Join(got, ","), "old@example.com") || !strings.Contains(strings.Join(got, ","), "warnable@example.com") {
		t.Fatalf("письма: %v", got)
	}
	if jobs("sent") != 2 || jobs("cancelled") != 1 || jobs("failed") != 1 || jobs("queued") != 0 {
		t.Fatalf("очередь: sent=%d cancelled=%d failed=%d queued=%d", jobs("sent"), jobs("cancelled"), jobs("failed"), jobs("queued"))
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id IN ($1, $2) AND inactive_warned_at IS NOT NULL`, vOld, vWarnable) != 2 {
		t.Fatal("отметка об отправке не поставлена")
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id IN ($1, $2) AND inactive_warned_at IS NULL`, vCancel, vFail) != 2 {
		t.Fatal("отменённое и неотправленное письмо не должны ставить отметку")
	}
	var lastErr string
	if err := mig.QueryRow(ctx, `SELECT last_error FROM inactive_account_warnings WHERE state = 'failed'`).Scan(&lastErr); err != nil || strings.Contains(lastErr, "fail@example.com") {
		t.Fatalf("ошибка без адреса: %q %v", lastErr, err)
	}

	// Повторный запуск: письма не ставятся повторно (тот же цикл), удалять нечего.
	if out := run(); !strings.Contains(out, "inactive_accounts=0 inactive_warnings=0") || !strings.Contains(out, "с ошибкой отправки (учётки не удаляются): 1") {
		t.Fatalf("повтор: %s", out)
	}
	w2 := &inactive.Service{DB: app, Mail: sender, MinInterval: time.Nanosecond, Sleep: func(time.Duration) {}}
	if did, err := w2.ProcessOne(ctx); err != nil || did {
		t.Fatalf("очередь должна быть пуста: %v %v", did, err)
	}

	// Прошло 31 сутки после письма: удаляется vOld (800 суток), vWarnable (710 < 730) — ещё нет;
	// vFail (письма не было) — нет, хотя неактивен дольше срока.
	exec1(`UPDATE viewer_users SET inactive_warned_at = now() - interval '31 days' WHERE id IN ($1, $2)`, vOld, vWarnable)
	exec1(`UPDATE viewer_users SET last_active_at = last_active_at - interval '1 day' WHERE id = $1`, vFail)
	if out := run(); !strings.Contains(out, "inactive_accounts=1 ") {
		t.Fatalf("после срока: %s", out)
	}
	if exists(vOld) || !exists(vWarnable) || !exists(vFail) || !exists(vBack) || !exists(vFresh) {
		t.Fatal("удалены не те учётки")
	}
	if n := id(`SELECT count(*) FROM viewer_users WHERE id = $1 AND inactive_warned_at IS NULL AND last_active_at > now() - interval '1 hour'`, vBack); n != 1 {
		t.Fatal("вход должен сбросить предупреждение и обновить активность")
	}
	// Журнал и метрики: счётчики и число неотправленных писем.
	row, err := db.New(app).LastRetentionRun(ctx)
	if err != nil {
		t.Fatal(err)
	}
	res, err := retention.ParseDetails(row.Details)
	if err != nil || res["inactive_accounts"] != 1 || retention.ParseFailed(row.Details) != 1 {
		t.Fatalf("журнал: %v %v %s", res, err, row.Details)
	}
	if strings.Contains(string(row.Details), "example.com") {
		t.Fatal("адреса в журнале")
	}
	// Рантайм не может ставить письма и удалять учётки.
	if _, err := app.Exec(ctx, `INSERT INTO inactive_account_warnings (viewer_id, active_at, warning_days) VALUES ($1, now(), 30)`, vRecent); err == nil {
		t.Fatal("goanime_app не должен ставить письма")
	}
	if _, err := app.Exec(ctx, `DELETE FROM viewer_users WHERE id = $1`, vRecent); err == nil {
		t.Fatal("goanime_app не должен удалять учётки")
	}
}
