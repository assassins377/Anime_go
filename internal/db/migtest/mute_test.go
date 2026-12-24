package migtest

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"goanime/internal/db"
	"goanime/internal/mute"
)

// TestUserMuteAsAppRole — пользовательский mute (00049, ADR 0094) на настоящей БД под рантайм-ролью:
// запрет скрыть себя, идемпотентный повтор, предел 500, поиск автора видимого комментария серии и статьи,
// список без почты, выгрузка без почты скрытого зрителя, каскад при удалении любого из двух аккаунтов.
func TestUserMuteAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx := m.ctx
	appPool := m.app.DB.(*pgxpool.Pool)
	svc := mute.Service{DB: appPool}

	var ep int64
	var slug string
	var number int
	if err := m.owner.QueryRow(ctx, `SELECT e.id, a.slug, e.number FROM episodes e JOIN anime a ON a.id = e.anime_id WHERE e.id = $1`, m.episode).Scan(&ep, &slug, &number); err != nil {
		t.Fatal(err)
	}
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := m.owner.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.owner.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	count := func(sql string, args ...any) int64 { return id(sql, args...) }

	a := addViewer(t, m, "mute-a@example.com", "ru", true)
	b := addViewer(t, m, "mute-b@example.com", "ru", true)
	c := addViewer(t, m, "mute-c@example.com", "ru", true)
	dis := addViewer(t, m, "mute-dis@example.com", "ru", true)
	exec(`UPDATE viewer_users SET disabled = true WHERE id = $1`, dis)

	// Скрыть себя нельзя — и в сервисе, и ограничением БД.
	if err := svc.Mute(ctx, a, a); !errors.Is(err, mute.ErrSelf) {
		t.Fatalf("self-mute: %v, ждали ErrSelf", err)
	}
	if _, err := m.app.DB.Exec(ctx, `INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $1)`, a); err == nil || !strings.Contains(err.Error(), "viewer_mutes_not_self") {
		t.Fatalf("CHECK self-mute: %v", err)
	}
	// Заблокированного скрыть нельзя.
	if err := svc.Mute(ctx, a, dis); !errors.Is(err, mute.ErrNotFound) {
		t.Fatalf("mute заблокированного: %v, ждали ErrNotFound", err)
	}

	// Повтор идемпотентен.
	for i := 0; i < 3; i++ {
		if err := svc.Mute(ctx, a, b); err != nil {
			t.Fatalf("mute #%d: %v", i, err)
		}
	}
	if n := count(`SELECT count(*) FROM viewer_mutes WHERE user_id = $1`, a); n != 1 {
		t.Fatalf("после повторов записей %d, ждали 1", n)
	}
	// Скрытие одностороннее: у b ничего не скрыто.
	if set, err := svc.MutedSet(ctx, b); err != nil || len(set) != 0 {
		t.Fatalf("MutedSet(b): %v %v", set, err)
	}
	if set, err := svc.MutedSet(ctx, a); err != nil || !set[b] || len(set) != 1 {
		t.Fatalf("MutedSet(a): %v %v", set, err)
	}

	// Авторы видимых комментариев.
	ec := id(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, $2, 'bob episode comment') RETURNING id`, ep, b)
	hidden := id(`INSERT INTO episode_comments (episode_id, viewer_id, body, hidden_at) VALUES ($1, $2, 'hidden comment', now()) RETURNING id`, ep, c)
	if got, err := svc.EpisodeCommentAuthor(ctx, slug, number, ec); err != nil || got != b {
		t.Fatalf("EpisodeCommentAuthor: %d %v", got, err)
	}
	if _, err := svc.EpisodeCommentAuthor(ctx, slug, number, hidden); !errors.Is(err, mute.ErrNotFound) {
		t.Fatalf("скрытый модерацией комментарий: %v", err)
	}
	if _, err := svc.EpisodeCommentAuthor(ctx, "other-slug", number, ec); !errors.Is(err, mute.ErrNotFound) {
		t.Fatalf("чужой slug: %v", err)
	}
	art := id(`INSERT INTO articles (slug, title, body, status, published_at) VALUES ('mute-article', 'Mute article', repeat('text ', 10), 'published', now()) RETURNING id`)
	ac := id(`INSERT INTO article_comments (article_id, viewer_id, body) VALUES ($1, $2, 'carol article comment') RETURNING id`, art, c)
	if got, err := svc.ArticleCommentAuthor(ctx, "mute-article", ac); err != nil || got != c {
		t.Fatalf("ArticleCommentAuthor: %d %v", got, err)
	}
	if _, err := svc.ArticleCommentAuthor(ctx, "other-article", ac); !errors.Is(err, mute.ErrNotFound) {
		t.Fatalf("чужая статья: %v", err)
	}

	// Предел 500: c уже скрыл 499, 500-й проходит, повтор 500-го проходит, 501-й — ErrLimit.
	exec(`INSERT INTO viewer_users (email, password_hash, nickname)
		SELECT 'mute-bulk-' || g || '@example.com', '$argon2id$test', 'bulk' || g FROM generate_series(1, 501) g`)
	exec(`INSERT INTO viewer_mutes (user_id, muted_user_id)
		SELECT $1, id FROM viewer_users WHERE email LIKE 'mute-bulk-%' ORDER BY id LIMIT 499`, c)
	var t500, t501 int64
	if err := m.owner.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email LIKE 'mute-bulk-%' ORDER BY id OFFSET 499 LIMIT 1`).Scan(&t500); err != nil {
		t.Fatal(err)
	}
	if err := m.owner.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email LIKE 'mute-bulk-%' ORDER BY id OFFSET 500 LIMIT 1`).Scan(&t501); err != nil {
		t.Fatal(err)
	}
	if err := svc.Mute(ctx, c, t500); err != nil {
		t.Fatalf("500-й mute: %v", err)
	}
	if err := svc.Mute(ctx, c, t500); err != nil {
		t.Fatalf("повтор 500-го mute: %v", err)
	}
	if err := svc.Mute(ctx, c, t501); !errors.Is(err, mute.ErrLimit) {
		t.Fatalf("501-й mute: %v, ждали ErrLimit", err)
	}
	if n := count(`SELECT count(*) FROM viewer_mutes WHERE user_id = $1`, c); n != mute.MaxMutes {
		t.Fatalf("у c %d записей, ждали %d", n, mute.MaxMutes)
	}

	// Снятие скрытия действует сразу и только для своей строки.
	if err := svc.Unmute(ctx, b, a); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_mutes WHERE user_id = $1 AND muted_user_id = $2`, a, b); n != 1 {
		t.Fatal("чужое снятие удалило запись a→b")
	}
	if err := svc.Unmute(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	if set, _ := svc.MutedSet(ctx, a); len(set) != 0 {
		t.Fatalf("после unmute: %v", set)
	}
	if err := svc.Mute(ctx, a, b); err != nil {
		t.Fatal(err)
	}

	// Список: публичные поля, без почты.
	exec(`UPDATE viewer_users SET nickname = 'Боб', public_id = 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', profile_public = true WHERE id = $1`, b)
	list, _, err := svc.List(ctx, a, 1, 20)
	if err != nil || len(list) != 1 || list[0].UserID != b || list[0].Nickname != "Боб" || list[0].PublicID != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("List: %+v %v", list, err)
	}
	if s := fmt.Sprintf("%+v", list); strings.Contains(s, "@example.com") {
		t.Fatalf("в списке почта: %s", s)
	}

	// Выгрузка: раздел viewer_mutes без почты скрытого зрителя.
	row, err := db.New(appPool).ExportViewerData(ctx, db.ExportViewerDataParams{ViewerID: a, Lim: 1000})
	if err != nil {
		t.Fatalf("выгрузка: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(row.Data, &doc); err != nil {
		t.Fatal(err)
	}
	var mutes []map[string]any
	if err := json.Unmarshal(doc["viewer_mutes"], &mutes); err != nil || len(mutes) != 1 {
		t.Fatalf("viewer_mutes в выгрузке: %s %v", doc["viewer_mutes"], err)
	}
	if strings.Contains(string(doc["viewer_mutes"]), "@example.com") || strings.Contains(string(doc["viewer_mutes"]), "email") {
		t.Fatalf("почта в разделе viewer_mutes: %s", doc["viewer_mutes"])
	}
	if mutes[0]["code"] != "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" {
		t.Fatalf("код профиля в выгрузке: %v", mutes[0])
	}

	// Каскад: удаление скрытого зрителя и удаление скрывшего убирают записи.
	exec(`INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2)`, b, a)
	exec(`DELETE FROM viewer_users WHERE id = $1`, b)
	if n := count(`SELECT count(*) FROM viewer_mutes WHERE user_id = $1 OR muted_user_id = $1`, b); n != 0 {
		t.Fatalf("после удаления скрытого осталось %d", n)
	}
	if err := svc.Mute(ctx, a, c); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM viewer_users WHERE id = $1`, a)
	if n := count(`SELECT count(*) FROM viewer_mutes WHERE user_id = $1 OR muted_user_id = $1`, a); n != 0 {
		t.Fatalf("после удаления скрывшего осталось %d", n)
	}
}
