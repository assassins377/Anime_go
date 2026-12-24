package migtest

import (
	"encoding/json"
	"testing"
	"time"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/manage"
	"goanime/internal/notify"
	"goanime/internal/retention"
)

func TestInAppNotificationsAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	// EmailOff=true, InAppOn=true: уведомления на сайте работают независимо от почты.
	ns := &notify.Service{DB: m.app.DB, EmailOff: true, InAppOn: true}
	m.app.OnEpisodePublished = ns.RecordRelease
	grantRights(t, m)

	var aid int64
	var slug string
	if err := m.owner.QueryRow(ctx, `SELECT a.id, a.slug FROM anime a JOIN episodes e ON e.anime_id = a.id WHERE e.id = $1`, m.episode).Scan(&aid, &slug); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE anime SET status = 'published' WHERE id = $1`, aid); err != nil {
		t.Fatal(err)
	}

	uConfirmed := addViewer(t, m, "inapp-conf@example.com", "ru", true)
	uUnconfirmed := addViewer(t, m, "inapp-unconf@example.com", "en", false)
	uOptOut := addViewer(t, m, "inapp-optout@example.com", "ru", true)
	uDisabled := addViewer(t, m, "inapp-dis@example.com", "ru", true)
	if err := db.New(m.app.DB).OptOutEpisodeNotify(ctx, uOptOut); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE viewer_users SET disabled = true WHERE id = $1`, uDisabled); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{uConfirmed, uUnconfirmed, uOptOut, uDisabled} {
		if _, err := ns.ToggleFollow(ctx, id, slug); err != nil {
			t.Fatal(err)
		}
	}

	// Публикация серии: запись в episode_notification_releases.
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}

	// Постановка уведомлений на сайте: получают все 3 активных подписчика (даже неподтверждённый и отписанный от писем),
	// но не заблокированный. enqueued_at для писем при этом остаётся NULL.
	n, err := ns.FanoutInAppDue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("создано %d уведомлений, ждали 3", n)
	}
	var emailEnq *time.Time
	if err := m.owner.QueryRow(ctx, `SELECT enqueued_at FROM episode_notification_releases WHERE episode_id = $1`, m.episode).Scan(&emailEnq); err != nil {
		t.Fatal(err)
	}
	if emailEnq != nil {
		t.Fatalf("enqueued_at писем не должен был заполниться: %v", emailEnq)
	}

	// Идемпотентность: повторный вызов FanoutInAppDue и прямой FanoutInAppEpisodeNotify ничего не дублируют.
	if n2, err := ns.FanoutInAppDue(ctx); err != nil || n2 != 0 {
		t.Fatalf("повторный fanout: %d %v", n2, err)
	}
	if dup, err := db.New(m.app.DB).FanoutInAppEpisodeNotify(ctx, m.episode); err != nil || dup != 0 {
		t.Fatalf("повторная вставка по dedupe_key: %d %v", dup, err)
	}

	// Счётчик непрочитанных и список.
	for _, id := range []int64{uConfirmed, uUnconfirmed, uOptOut} {
		cnt, err := ns.UnreadCount(ctx, id)
		if err != nil || cnt != 1 {
			t.Fatalf("user %d unread=%d err=%v", id, cnt, err)
		}
	}
	if cnt, err := ns.UnreadCount(ctx, uDisabled); err != nil || cnt != 0 {
		t.Fatalf("disabled unread=%d err=%v", cnt, err)
	}

	items, hasMore, err := ns.ListNotifications(ctx, uConfirmed, 1, 20, i18n.RU)
	if err != nil || hasMore || len(items) != 1 || items[0].Read || items[0].AnimeSlug != slug {
		t.Fatalf("list: items=%+v hasMore=%v err=%v", items, hasMore, err)
	}
	nid := items[0].ID

	// Изоляция пользователей: чужой не может отметить уведомление uConfirmed прочитанным.
	if err := ns.MarkRead(ctx, uUnconfirmed, nid); err != nil {
		t.Fatal(err)
	}
	if cnt, err := ns.UnreadCount(ctx, uConfirmed); err != nil || cnt != 1 {
		t.Fatalf("чужой MarkRead не должен менять счётчик: %d %v", cnt, err)
	}

	// Свой MarkRead работает.
	if err := ns.MarkRead(ctx, uConfirmed, nid); err != nil {
		t.Fatal(err)
	}
	if cnt, err := ns.UnreadCount(ctx, uConfirmed); err != nil || cnt != 0 {
		t.Fatalf("после MarkRead ожидалось 0, есть %d %v", cnt, err)
	}

	// MarkAllRead у uUnconfirmed.
	if err := ns.MarkAllRead(ctx, uUnconfirmed); err != nil {
		t.Fatal(err)
	}
	if cnt, err := ns.UnreadCount(ctx, uUnconfirmed); err != nil || cnt != 0 {
		t.Fatalf("после MarkAllRead ожидалось 0, есть %d %v", cnt, err)
	}

	// Экспорт данных включает in_app_notifications и totals.in_app_notifications.
	exp, err := db.New(m.app.DB).ExportViewerData(ctx, db.ExportViewerDataParams{ViewerID: uConfirmed, Lim: 100})
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		InApp []struct {
			Kind  string `json:"kind"`
			Anime string `json:"anime"`
		} `json:"in_app_notifications"`
		Totals map[string]int `json:"totals"`
	}
	if err := json.Unmarshal(exp.Data, &parsed); err != nil {
		t.Fatal(err)
	}
	if len(parsed.InApp) != 1 || parsed.InApp[0].Kind != "episode_published" || parsed.InApp[0].Anime != slug || parsed.Totals["in_app_notifications"] != 1 {
		t.Fatalf("экспорт: %+v", parsed)
	}

	// Очистка по срокам хранения (retention): состарим read_at у uConfirmed на 91 сутки.
	// uUnconfirmed (прочитано сейчас) и uOptOut (не прочитано) должны остаться.
	if _, err := m.owner.Exec(ctx, `UPDATE viewer_notifications SET read_at = now() - interval '91 days' WHERE user_id = $1`, uConfirmed); err != nil {
		t.Fatal(err)
	}
	res, err := retention.Run(ctx, m.owner, retention.Defaults, false)
	if err != nil {
		t.Fatal(err)
	}
	if res["read_notifications"] != 1 {
		t.Fatalf("retention read_notifications=%d, ждали 1", res["read_notifications"])
	}
	var left int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM viewer_notifications`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 2 {
		t.Fatalf("после retention должно остаться 2 уведомления, есть %d", left)
	}

	// Каскадное удаление аккаунта (delete_viewer_accounts) удаляет уведомления пользователя.
	if del, err := db.New(m.owner).DeleteViewerAccounts(ctx, []int64{uOptOut}); err != nil || del != 1 {
		t.Fatalf("delete_viewer_accounts: %d %v", del, err)
	}
	var optOutLeft int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM viewer_notifications WHERE user_id = $1`, uOptOut).Scan(&optOutLeft); err != nil {
		t.Fatal(err)
	}
	if optOutLeft != 0 {
		t.Fatalf("уведомления удалённого аккаунта должны исчезнуть каскадом, осталось %d", optOutLeft)
	}
}
