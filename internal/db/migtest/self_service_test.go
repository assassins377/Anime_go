package migtest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/mail"
	"goanime/internal/viewer"
)

// TestViewerSelfService — ADR 0087 на настоящей БД под рантайм-ролью: полнота выгрузки и отсутствие в ней
// секретов и чужих данных, повторная выгрузка и неверные пароли ограничены, удаление требует пароль и слово
// подтверждения, не проходит при действующей санкции, каскад как у удаления неактивных и по запросу,
// обезличивание комментариев и обращений, приглашение с адресом удаляется, журнал без адреса,
// письмо-подтверждение через тестовый отправитель, рантайм-роль не вызывает delete_viewer_accounts,
// bin/admin viewer-delete использует ту же функцию.
func TestViewerSelfService(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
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
	const pw = "correct horse battery staple"
	hash, err := auth.HashPassword(pw)
	if err != nil {
		t.Fatal(err)
	}
	mkViewer := func(email string) int64 {
		return id(`INSERT INTO viewer_users (email, password_hash, email_confirmed_at, nickname) VALUES ($1, $2, now(), split_part($1, '@', 1)) RETURNING id`, email, hash)
	}
	rec := &mail.Recorder{}
	svc := viewer.Service{DB: app, Mail: rec, SyncMail: true, BaseURL: "https://example.test"}

	staff := id(`INSERT INTO admin_users (username, password_hash) VALUES ('staffer', '$argon2id$x') RETURNING id`)
	anime := id(`INSERT INTO anime (slug, title, kind, year) VALUES ('self-test', 'Self Test', 'tv', 2020) RETURNING id`)
	ep := id(`INSERT INTO episodes (anime_id, number) VALUES ($1, 1) RETURNING id`, anime)
	art := id(`INSERT INTO articles (slug, title, body) VALUES ('self-article', 'Article', repeat('text ', 20)) RETURNING id`)

	a := mkViewer("alice@example.com")
	b := mkViewer("bob@example.com")
	avA := strings.Repeat("a", 32)
	avP := strings.Repeat("b", 32)
	exec1(`UPDATE viewer_users SET avatar_key = $2, avatar_pending_key = $3, avatar_pending_at = now(), bio = 'about alice' WHERE id = $1`, a, avA, avP)
	// Данные Алисы во всех таблицах выгрузки и данные Боба, которых в выгрузке быть не должно.
	for _, u := range []int64{a, b} {
		exec1(`INSERT INTO viewer_watch_progress (user_id, episode_id, position_sec, duration_sec) VALUES ($1, $2, 10, 100)`, u, ep)
		exec1(`INSERT INTO viewer_favorites (viewer_id, anime_id) VALUES ($1, $2)`, u, anime)
		exec1(`INSERT INTO viewer_watchlist (viewer_id, anime_id) VALUES ($1, $2)`, u, anime)
		exec1(`INSERT INTO anime_follows (viewer_id, anime_id) VALUES ($1, $2)`, u, anime)
		exec1(`INSERT INTO anime_ratings (user_id, anime_id, score) VALUES ($1, $2, 4)`, u, anime)
		exec1(`INSERT INTO article_likes (article_id, user_id) VALUES ($1, $2)`, art, u)
		exec1(`INSERT INTO article_bookmarks (article_id, user_id) VALUES ($1, $2)`, art, u)
		exec1(`INSERT INTO episode_notification_jobs (viewer_id, episode_id, state, unsub_token_hash) VALUES ($1, $2, 'sent', $3)`, u, ep, sha256Of(fmt.Sprintf("secret-unsub-%d", u)))
	}
	ecA := id(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, $2, 'alice episode comment') RETURNING id`, ep, a)
	id(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, $2, 'bob episode comment') RETURNING id`, ep, b)
	acA := id(`INSERT INTO article_comments (article_id, viewer_id, body) VALUES ($1, $2, 'alice article comment') RETURNING id`, art, a)
	exec1(`INSERT INTO comment_reports (target_kind, target_id, reporter_id, reason, details, note) VALUES ('episode_comment', $1, $2, 'spam', 'alice report details', 'staff-secret-note')`, ecA, a)
	fbA := id(`INSERT INTO feedback_messages (ref, category, subject, body, reply_email, viewer_id, note) VALUES ('FB-AAAAAAA1', 'question', 'Alice subject', 'alice feedback body', 'alice-reply@example.com', $1, 'staff-secret-note') RETURNING id`, a)
	exec1(`INSERT INTO feedback_replies (feedback_id, author_id, body) VALUES ($1, $2, 'staff reply text')`, fbA, staff)
	exec1(`INSERT INTO feedback_messages (ref, category, subject, body, viewer_id) VALUES ('FB-BBBBBBB1', 'question', 'Bob subject', 'bob feedback body', $1)`, b)
	sanc := id(`INSERT INTO viewer_sanctions (viewer_id, kind, reason, starts_at, ends_at, issued_by) VALUES ($1, 'comments', 'alice sanction reason', now() - interval '2 days', now() + interval '30 days', $2) RETURNING id`, a, staff)
	exec1(`INSERT INTO sanction_appeals (sanction_id, viewer_id, body, note) VALUES ($1, $2, 'alice appeal text', 'staff-secret-note')`, sanc, a)
	exec1(`INSERT INTO viewer_invites (email, token_hash, created_by, expires_at, used_at, user_id) VALUES ('alice@example.com', $1, $2, now() + interval '1 day', now(), $3)`, sha256Of("invite-token"), staff, a)
	exec1(`INSERT INTO viewer_sanctions (viewer_id, kind, reason) VALUES ($1, 'comments', 'bob sanction reason')`, b)
	// Пользовательский mute (00049, ADR 0094): Алиса скрыла Боба; Боб скрыл Алису — этого в выгрузке Алисы быть не должно.
	exec1(`INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2), ($2, $1)`, a, b)

	tok, err := svc.Login(ctx, "alice@example.com", pw, "192.0.2.1")
	if err != nil {
		t.Fatalf("вход: %v", err)
	}
	other, err := svc.Login(ctx, "alice@example.com", pw, "192.0.2.1") // вторая сессия
	if err != nil {
		t.Fatal(err)
	}

	// --- Выгрузка ---
	if _, err := svc.ExportData(ctx, tok, "wrong password here"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatalf("неверный пароль: %v", err)
	}
	if _, err := svc.ExportData(ctx, "x", pw); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("без сессии: %v", err)
	}
	ex, err := svc.ExportData(ctx, tok, pw)
	if err != nil {
		t.Fatalf("выгрузка: %v", err)
	}
	if ex.AvatarKey != avA || ex.AvatarPendingKey != avP {
		t.Fatalf("ключи аватара: %q %q", ex.AvatarKey, ex.AvatarPendingKey)
	}
	var doc struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
		Data    map[string]json.RawMessage
	}
	if err := json.Unmarshal(ex.JSON, &doc); err != nil || doc.Format != viewer.ExportFormat || doc.Version != viewer.ExportVersion {
		t.Fatalf("формат: %v %+v", err, doc.Format)
	}
	for _, k := range []string{"profile", "active_sessions", "watch_history", "favorites", "watchlist", "follows", "episode_notifications",
		"ratings", "article_likes", "article_bookmarks", "episode_comments", "article_comments", "reports_filed", "feedback", "sanctions",
		"appeals", "inactivity_warnings", "account_events", "viewer_mutes", "totals"} {
		if _, ok := doc.Data[k]; !ok {
			t.Errorf("в выгрузке нет раздела %q", k)
		}
	}
	count := func(k string) int {
		var l []json.RawMessage
		if err := json.Unmarshal(doc.Data[k], &l); err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		return len(l)
	}
	want := map[string]int{"active_sessions": 2, "watch_history": 1, "favorites": 1, "watchlist": 1, "follows": 1, "episode_notifications": 1,
		"ratings": 1, "article_likes": 1, "article_bookmarks": 1, "episode_comments": 1, "article_comments": 1, "reports_filed": 1,
		"feedback": 1, "sanctions": 1, "appeals": 1, "viewer_mutes": 1}
	for k, n := range want {
		if got := count(k); got != n {
			t.Errorf("%s: %d записей, ждали %d", k, got, n)
		}
	}
	all := dataOnly(t, ex.JSON)
	for _, must := range []string{"alice@example.com", "about alice", "alice episode comment", "alice article comment", "alice report details",
		"alice feedback body", "alice-reply@example.com", "staff reply text", "alice sanction reason", "alice appeal text", "self-test", "Self Test"} {
		if !strings.Contains(all, must) {
			t.Errorf("в выгрузке нет %q", must)
		}
	}
	// Секреты, чужие данные и заметки персонала в выгрузку не попадают.
	for _, bad := range []string{"password_hash", "$argon2", "token", "unsub", "secret-unsub", "bob@example.com", "bob episode comment", "bob feedback body",
		"bob sanction reason", "staff-secret-note", "staffer", "token_hash", "issued_by", "handled_by", "decided_by", "192.0.2.1"} {
		if strings.Contains(all, bad) {
			t.Errorf("в выгрузке не должно быть %q", bad)
		}
	}
	// Журнал: факт выгрузки без адреса.
	if n := id(`SELECT count(*) FROM admin_audit_log WHERE action = 'viewer.data_export' AND object_id = $1 AND actor = 'viewer:self' AND details::text !~ 'example'`, a); n != 1 {
		t.Fatalf("запись журнала выгрузки: %d", n)
	}
	// Повтор в течение часа — отказ; чужие попытки не мешают.
	if _, err := svc.ExportData(ctx, tok, pw); !errors.Is(err, viewer.ErrExportLimit) {
		t.Fatalf("повторная выгрузка: %v", err)
	}

	// --- Удаление: проверки до удаления ---
	if _, err := svc.DeleteSelf(ctx, tok, pw, "нет"); !errors.Is(err, viewer.ErrConfirm) {
		t.Fatalf("без слова: %v", err)
	}
	if _, err := svc.DeleteSelf(ctx, tok, "wrong password here", "удалить"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatalf("неверный пароль: %v", err)
	}
	if _, err := svc.DeleteSelf(ctx, "x", pw, "удалить"); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("без сессии: %v", err)
	}
	if _, err := svc.DeleteSelf(ctx, tok, pw, "удалить"); !errors.Is(err, viewer.ErrSanctioned) {
		t.Fatalf("при действующей санкции: %v", err)
	}
	if has, err := svc.HasActiveSanction(ctx, a); err != nil || !has {
		t.Fatalf("HasActiveSanction: %v %v", has, err)
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id = $1`, a) != 1 || len(rec.Msgs) != 0 {
		t.Fatal("аккаунт удалён или письмо отправлено при отказе")
	}
	// Неверные пароли ограничены: после лимита даже верный пароль отклоняется до окончания окна.
	for i := 0; i < 8; i++ {
		_, err = svc.DeleteSelf(ctx, other, "wrong password here", "удалить")
	}
	if !errors.Is(err, viewer.ErrThrottled) {
		t.Fatalf("лимит неверных паролей: %v", err)
	}
	if _, err := svc.DeleteSelf(ctx, other, pw, "удалить"); !errors.Is(err, viewer.ErrThrottled) {
		t.Fatalf("верный пароль в окне лимита: %v", err)
	}
	// Санкцию снимают — удаление проходит.
	exec1(`UPDATE viewer_sanctions SET revoked_at = now() WHERE id = $1`, sanc)
	exec1(`DELETE FROM login_throttle WHERE key LIKE 'vreauth:%'`)

	res, err := svc.DeleteSelf(ctx, tok, pw, "  Удалить ")
	if err != nil {
		t.Fatalf("удаление: %v", err)
	}
	if res.AvatarKey != avA || res.AvatarPendingKey != avP {
		t.Fatalf("ключи аватара после удаления: %+v", res)
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id = $1`, a) != 0 || id(`SELECT count(*) FROM viewer_users WHERE id = $1`, b) != 1 {
		t.Fatal("удалена не та учётка")
	}
	for _, q := range []string{
		`SELECT count(*) FROM viewer_sessions WHERE user_id = $1`, `SELECT count(*) FROM viewer_watch_progress WHERE user_id = $1`,
		`SELECT count(*) FROM viewer_favorites WHERE viewer_id = $1`, `SELECT count(*) FROM viewer_watchlist WHERE viewer_id = $1`,
		`SELECT count(*) FROM anime_follows WHERE viewer_id = $1`, `SELECT count(*) FROM anime_ratings WHERE user_id = $1`,
		`SELECT count(*) FROM article_likes WHERE user_id = $1`, `SELECT count(*) FROM article_bookmarks WHERE user_id = $1`,
		`SELECT count(*) FROM episode_notification_jobs WHERE viewer_id = $1`, `SELECT count(*) FROM viewer_sanctions WHERE viewer_id = $1`,
		`SELECT count(*) FROM sanction_appeals WHERE viewer_id = $1`, `SELECT count(*) FROM viewer_invites WHERE user_id = $1`,
	} {
		if n := id(q, a); n != 0 {
			t.Errorf("%s: осталось %d", q, n)
		}
	}
	if id(`SELECT count(*) FROM viewer_invites WHERE email = 'alice@example.com'`) != 0 {
		t.Error("приглашение с адресом осталось")
	}
	// Обезличивание: комментарии, обращение и жалоба остаются без привязки.
	if id(`SELECT count(*) FROM episode_comments WHERE id = $1 AND viewer_id IS NULL AND body = 'alice episode comment'`, ecA) != 1 ||
		id(`SELECT count(*) FROM article_comments WHERE id = $1 AND viewer_id IS NULL`, acA) != 1 ||
		id(`SELECT count(*) FROM feedback_messages WHERE id = $1 AND viewer_id IS NULL`, fbA) != 1 ||
		id(`SELECT count(*) FROM comment_reports WHERE reporter_id IS NULL AND details = 'alice report details'`) != 1 {
		t.Error("комментарии, обращение и жалоба должны остаться без привязки к аккаунту")
	}
	// Данные Боба не тронуты.
	if id(`SELECT count(*) FROM viewer_watch_progress WHERE user_id = $1`, b) != 1 || id(`SELECT count(*) FROM viewer_sanctions WHERE viewer_id = $1`, b) != 1 {
		t.Error("данные другого зрителя затронуты")
	}
	// Все сессии мертвы.
	if _, err := svc.Session(ctx, tok); !errors.Is(err, viewer.ErrNoSession) {
		t.Errorf("сессия после удаления: %v", err)
	}
	if _, err := svc.Session(ctx, other); !errors.Is(err, viewer.ErrNoSession) {
		t.Errorf("вторая сессия после удаления: %v", err)
	}
	// Журнал без адреса и IP.
	var det, actor, ip string
	if err := mig.QueryRow(ctx, `SELECT details::text, actor, ip FROM admin_audit_log WHERE action = 'viewer.self_delete' AND object_id = $1`, a).Scan(&det, &actor, &ip); err != nil {
		t.Fatal(err)
	}
	if actor != viewer.ActorSelf || ip != "" || strings.Contains(det, "@") {
		t.Errorf("журнал удаления: %q %q %q", det, actor, ip)
	}
	// Письмо-подтверждение — на прежний адрес, без секретов.
	if len(rec.Msgs) != 1 || rec.Msgs[0].To != "alice@example.com" || !strings.Contains(rec.Msgs[0].Subject, "удалён") ||
		strings.Contains(rec.Msgs[0].Text, tok) || strings.Contains(rec.Msgs[0].Text, pw) {
		t.Fatalf("письмо-подтверждение: %+v", rec.Msgs)
	}

	// --- Права: рантайм-роль не вызывает общую функцию напрямую ---
	if _, err := app.Exec(ctx, `SELECT delete_viewer_accounts(ARRAY[$1::bigint])`, b); err == nil {
		t.Fatal("goanime_app смог вызвать delete_viewer_accounts")
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id = $1`, b) != 1 {
		t.Fatal("учётка Боба удалена")
	}
	var st string
	if err := app.QueryRow(ctx, `SELECT viewer_delete_self($1)`, sha256Of("no-such-session")).Scan(&st); err != nil || st != "no_session" {
		t.Fatalf("viewer_delete_self без сессии: %q %v", st, err)
	}
	if _, err := app.Exec(ctx, `DELETE FROM viewer_users WHERE id = $1`, b); err == nil {
		t.Fatal("goanime_app смог DELETE viewer_users")
	}

	// --- bin/admin viewer-delete: та же функция, запись журнала без адреса ---
	bin := buildAdmin(t)
	cmd := exec.Command(bin, "viewer-delete", "bob@example.com")
	cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("viewer-delete: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "example.com") {
		t.Fatalf("адрес в выводе: %s", out)
	}
	if id(`SELECT count(*) FROM viewer_users WHERE id = $1`, b) != 0 ||
		id(`SELECT count(*) FROM admin_audit_log WHERE action = 'viewer.delete' AND object_id = $1 AND actor = 'cli:tester' AND details::text !~ 'example'`, b) != 1 ||
		id(`SELECT count(*) FROM viewer_sanctions WHERE viewer_id = $1`, b) != 0 {
		t.Fatal("viewer-delete: учётка, журнал или каскад")
	}
	cmd = exec.Command(bin, "viewer-delete", "nobody@example.com")
	cmd.Env = []string{"MIGRATE_DATABASE_URL=" + mdsn, "USER=tester"}
	if out, err := cmd.CombinedOutput(); err == nil || strings.Contains(string(out), "nobody@") {
		t.Fatalf("несуществующий адрес: err=%v out=%s", err, out)
	}
}

func sha256Of(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// dataOnly — только раздел data выгрузки (пояснения в notes упоминают слова «token», «password hash»).
func dataOnly(t *testing.T, b []byte) string {
	t.Helper()
	var d struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	return string(d.Data)
}
