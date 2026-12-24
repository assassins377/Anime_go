package migtest

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/article"
	"goanime/internal/comment"
	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/manage"
	"goanime/internal/moderation"
	"goanime/internal/notify"
)

// TestNotificationRepliesAndModerationAsAppRole — ADR 0096: ответы на комментарии серий и статей,
// санкции и решения по апелляциям создают уведомления на сайте; себе, скрытому автору и заблокированному
// получателю не создаются; повтор по dedupe_key ничего не дублирует; выгрузка без почты и заметок.
func TestNotificationRepliesAndModerationAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx := m.ctx
	appPool := m.app.DB.(*pgxpool.Pool)
	grantRights(t, m)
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

	var slug string
	var number int
	if err := m.owner.QueryRow(ctx, `SELECT a.slug, e.number FROM episodes e JOIN anime a ON a.id = e.anime_id WHERE e.id = $1`, m.episode).Scan(&slug, &number); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE episodes SET status = 'published', published_at = now() - interval '1 hour' WHERE id = $1`, m.episode)
	exec(`UPDATE anime SET status = 'published' WHERE id = (SELECT anime_id FROM episodes WHERE id = $1)`, m.episode)

	a := addViewer(t, m, "nx-a@example.com", "ru", true)
	b := addViewer(t, m, "nx-b@example.com", "ru", true)
	c := addViewer(t, m, "nx-c@example.com", "ru", true)
	dis := addViewer(t, m, "nx-dis@example.com", "ru", true)

	cs := comment.Service{DB: appPool, NotifyReplies: true, RespectMutes: true}
	as := article.Service{DB: appPool, NotifyReplies: true, RespectMutes: true}
	off := comment.Service{DB: appPool}
	aoff := article.Service{DB: appPool}

	// --- Серии ---
	root, err := cs.Add(ctx, slug, int64(number), a, "WW", "комментарий автора A", 0)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications`); n != 0 {
		t.Fatalf("корневой комментарий создал %d уведомлений", n)
	}
	reply, err := cs.Add(ctx, slug, int64(number), b, "WW", "ответ зрителя B на A секретный текст", root)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'episode_comment_reply' AND comment_id = $2`, a, reply); n != 1 {
		t.Fatalf("ответ B: уведомлений у A %d, ждали 1", n)
	}
	// Идемпотентность по dedupe_key.
	if n, err := db.New(appPool).InsertEpisodeCommentReplyNotification(ctx, db.InsertEpisodeCommentReplyNotificationParams{ReplyID: reply, RespectMute: true}); err != nil || n != 0 {
		t.Fatalf("повторная вставка: %d %v", n, err)
	}
	// Ответ себе.
	if _, err := cs.Add(ctx, slug, int64(number), a, "WW", "отвечаю сам себе", root); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE kind = 'episode_comment_reply'`); n != 1 {
		t.Fatalf("после ответа себе: %d", n)
	}
	// A скрыл C: ответ C не уведомляет A.
	exec(`INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2)`, a, c)
	if _, err := cs.Add(ctx, slug, int64(number), c, "WW", "ответ скрытого зрителя C", root); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE kind = 'episode_comment_reply'`); n != 1 {
		t.Fatalf("после ответа скрытого: %d", n)
	}
	// user_mute выключен — скрытие не учитывается.
	rootC, err := cs.Add(ctx, slug, int64(number), c, "WW", "комментарий C", 0)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2)`, c, b)
	noMute := comment.Service{DB: appPool, NotifyReplies: true}
	if _, err := noMute.Add(ctx, slug, int64(number), b, "WW", "ответ B на C", rootC); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'episode_comment_reply'`, c); n != 1 {
		t.Fatalf("без user_mute скрытие не должно учитываться: %d", n)
	}
	// Заблокированный получатель.
	rootD, err := cs.Add(ctx, slug, int64(number), dis, "WW", "комментарий будущего заблокированного", 0)
	if err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE viewer_users SET disabled = true WHERE id = $1`, dis)
	if _, err := cs.Add(ctx, slug, int64(number), b, "WW", "ответ заблокированному", rootD); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1`, dis); n != 0 {
		t.Fatalf("заблокированный получил %d", n)
	}
	// Флаг выключен.
	before := count(`SELECT count(*) FROM viewer_notifications`)
	if _, err := off.Add(ctx, slug, int64(number), b, "WW", "ответ при выключенном флаге", root); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications`); n != before {
		t.Fatalf("при выключенном флаге создано %d", n-before)
	}

	// Список: ссылка на якорь ответа, без текста ответа.
	ns := &notify.Service{DB: appPool, InAppOn: true}
	items, _, err := ns.ListNotifications(ctx, a, 1, 20, i18n.RU)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Kind == "episode_comment_reply" {
			found = true
			want := "/anime/" + slug + "/episodes/"
			if !strings.HasPrefix(it.URL, want) || !strings.HasSuffix(it.URL, "#c"+itoa64(reply)) {
				t.Fatalf("ссылка ответа: %q", it.URL)
			}
			if it.Text == "" || strings.Contains(it.Text, "секретный") {
				t.Fatalf("подпись ответа: %q", it.Text)
			}
		}
	}
	if !found {
		t.Fatal("в списке A нет ответа")
	}
	// Скрытый ответ: якорь ведёт к разделу комментариев, текст не раскрывается.
	exec(`UPDATE episode_comments SET hidden_at = now() WHERE id = $1`, reply)
	items, _, _ = ns.ListNotifications(ctx, a, 1, 20, i18n.EN)
	for _, it := range items {
		if it.Kind == "episode_comment_reply" && !strings.HasSuffix(it.URL, "#comments-h") {
			t.Fatalf("скрытый ответ: ссылка %q", it.URL)
		}
	}

	// --- Статьи ---
	exec(`INSERT INTO articles (slug, title, body, status, published_at) VALUES ('nx-article', 'Notify article', repeat('text ', 10), 'published', now())`)
	aroot, err := as.AddComment(ctx, "nx-article", a, "", "комментарий A к статье", 0)
	if err != nil {
		t.Fatal(err)
	}
	areply, err := as.AddComment(ctx, "nx-article", b, "", "ответ B в статье тайный", aroot)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'article_comment_reply' AND article_comment_id = $2`, a, areply); n != 1 {
		t.Fatalf("ответ в статье: %d", n)
	}
	if n, err := db.New(appPool).InsertArticleCommentReplyNotification(ctx, db.InsertArticleCommentReplyNotificationParams{ReplyID: areply, RespectMute: true}); err != nil || n != 0 {
		t.Fatalf("повтор статьи: %d %v", n, err)
	}
	if _, err := as.AddComment(ctx, "nx-article", a, "", "сам себе в статье", aroot); err != nil {
		t.Fatal(err)
	}
	if _, err := as.AddComment(ctx, "nx-article", c, "", "ответ скрытого C в статье", aroot); err != nil {
		t.Fatal(err)
	}
	if _, err := aoff.AddComment(ctx, "nx-article", b, "", "ответ при выключенном флаге", aroot); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE kind = 'article_comment_reply'`); n != 1 {
		t.Fatalf("ответы в статье: всего %d, ждали 1", n)
	}
	items, _, _ = ns.ListNotifications(ctx, a, 1, 20, i18n.RU)
	found = false
	for _, it := range items {
		if it.Kind == "article_comment_reply" {
			found = true
			if it.URL != "/articles/nx-article#c"+itoa64(areply) || !strings.Contains(it.Text, "Notify article") || strings.Contains(it.Text, "тайный") {
				t.Fatalf("статья: %q %q", it.URL, it.Text)
			}
		}
	}
	if !found {
		t.Fatal("нет уведомления об ответе в статье")
	}

	// --- Модерация ---
	actor := manage.Actor{Name: "owner"}
	ms := moderation.Service{DB: appPool, NotifyDecisions: true}
	msOff := moderation.Service{DB: appPool}
	sid, err := ms.Issue(ctx, actor, a, moderation.KindComments, "секретная причина модератора", nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'moderation_sanction' AND sanction_id = $2`, a, sid); n != 1 {
		t.Fatalf("санкция: %d", n)
	}
	if n, err := db.New(appPool).InsertSanctionNotification(ctx, db.InsertSanctionNotificationParams{Kind: "moderation_sanction", SanctionID: sid}); err != nil || n != 0 {
		t.Fatalf("повтор санкции: %d %v", n, err)
	}
	apid, err := ms.Appeal(ctx, a, sid, "Прошу пересмотреть решение, больше не буду.")
	if err != nil {
		t.Fatal(err)
	}
	if err := ms.DecideAppeal(ctx, actor, "admin", apid, false, "внутренняя заметка модератора"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'moderation_appeal_rejected' AND appeal_id = $2`, a, apid); n != 1 {
		t.Fatalf("отклонение апелляции: %d", n)
	}
	if err := ms.Revoke(ctx, actor, sid, "снято вручную"); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'moderation_sanction_revoked' AND sanction_id = $2`, a, sid); n != 1 {
		t.Fatalf("снятие санкции: %d", n)
	}
	// Удовлетворённая апелляция: одно уведомление о решении, без отдельного «снята».
	sid2, err := ms.Issue(ctx, actor, b, moderation.KindRatings, "причина", nil)
	if err != nil {
		t.Fatal(err)
	}
	ap2, err := ms.Appeal(ctx, b, sid2, "Прошу пересмотреть решение по оценкам.")
	if err != nil {
		t.Fatal(err)
	}
	if err := ms.DecideAppeal(ctx, actor, "admin", ap2, true, ""); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'moderation_appeal_approved'`, b); n != 1 {
		t.Fatalf("удовлетворение: %d", n)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications WHERE user_id = $1 AND kind = 'moderation_sanction_revoked'`, b); n != 0 {
		t.Fatalf("лишнее уведомление о снятии: %d", n)
	}
	// Повторное решение — без изменений и без дублей.
	if err := ms.DecideAppeal(ctx, actor, "admin", ap2, true, ""); err == nil {
		t.Fatal("повторное решение должно быть отклонено")
	}
	// Флаг выключен.
	before = count(`SELECT count(*) FROM viewer_notifications`)
	sid3, err := msOff.Issue(ctx, actor, c, moderation.KindComments, "причина", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := msOff.Revoke(ctx, actor, sid3, ""); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM viewer_notifications`); n != before {
		t.Fatalf("модерация при выключенном флаге: +%d", n-before)
	}
	items, _, _ = ns.ListNotifications(ctx, a, 1, 20, i18n.RU)
	mods := 0
	for _, it := range items {
		if strings.HasPrefix(it.Kind, "moderation_") {
			mods++
			if it.URL != "/account" || it.Text == "" || strings.Contains(it.Text, "секрет") || strings.Contains(it.Text, "заметка") {
				t.Fatalf("модерация в списке: %q %q", it.URL, it.Text)
			}
		}
	}
	if mods != 3 {
		t.Fatalf("у A решений модерации %d, ждали 3", mods)
	}

	// --- Выгрузка ---
	exp, err := db.New(appPool).ExportViewerData(ctx, db.ExportViewerDataParams{ViewerID: a, Lim: 1000})
	if err != nil {
		t.Fatal(err)
	}
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(exp.Data, &parts); err != nil {
		t.Fatal(err)
	}
	js := string(parts["in_app_notifications"])
	for _, k := range []string{"episode_comment_reply", "article_comment_reply", "moderation_sanction", "moderation_appeal_rejected", "nx-article"} {
		if !strings.Contains(js, k) {
			t.Errorf("в выгрузке нет %s", k)
		}
	}
	for _, bad := range []string{"nx-b@example.com", "nx-c@example.com", "секретная причина", "внутренняя заметка", "секретный текст", "тайный"} {
		if strings.Contains(js, bad) {
			t.Errorf("выгрузка раскрывает %q", bad)
		}
	}
}

func itoa64(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
