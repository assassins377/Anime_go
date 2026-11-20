package migtest

import (
	"strings"
	"testing"
	"time"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/mail"
	"goanime/internal/manage"
	"goanime/internal/notify"
)

func addViewer(t *testing.T, m mediaEnv, email, locale string, confirmed bool) int64 {
	t.Helper()
	var confirmedAt any
	if confirmed {
		confirmedAt = time.Now()
	}
	var id int64
	err := m.owner.QueryRow(m.ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, locale)
		VALUES ($1, '$argon2id$test', $2, $3) RETURNING id`, email, confirmedAt, locale).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestEpisodeNotificationsAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	rec := &mail.Recorder{}
	ns := &notify.Service{DB: m.app.DB, Mail: rec, BaseURL: "https://hp.example", MinInterval: time.Millisecond, Sleep: func(time.Duration) {}}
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

	ru := addViewer(t, m, "ru@example.com", "ru", true)
	en := addViewer(t, m, "en@example.com", "en", true)
	unconf := addViewer(t, m, "wait@example.com", "ru", false)
	opted := addViewer(t, m, "no@example.com", "ru", true)
	if err := db.New(m.app.DB).OptOutEpisodeNotify(ctx, opted); err != nil {
		t.Fatal(err)
	}

	for _, id := range []int64{ru, en, unconf, opted} {
		if _, err := ns.ToggleFollow(ctx, id, slug); err != nil {
			t.Fatal(err)
		}
	}
	on, err := ns.Followed(ctx, ru, aid)
	if err != nil || !on {
		t.Fatalf("следование: %v %v", on, err)
	}
	if _, err := ns.ToggleFollow(ctx, ru, "no-such-title"); err != notify.ErrNotFound {
		t.Fatalf("неизвестный slug: %v", err)
	}

	list, err := ns.ListFollows(ctx, ru, i18n.RU)
	if err != nil || len(list) != 1 || list[0].Slug != slug {
		t.Fatalf("список: %+v %v", list, err)
	}

	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	n, err := ns.FanoutDue(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("в очереди %d, ждали 2 (подтверждённые без отказа)", n)
	}
	// Повторная постановка не добавляет строк.
	n2, err := ns.FanoutDue(ctx)
	if err != nil || n2 != 0 {
		t.Fatalf("повторная постановка: %d %v", n2, err)
	}

	var jobs int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM episode_notification_jobs WHERE episode_id = $1`, m.episode).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 2 {
		t.Fatalf("заданий %d", jobs)
	}

	// Идемпотентность: снять и опубликовать снова — новая рассылка не создаётся.
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, false); err != nil {
		t.Fatal(err)
	}
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	if n, err := ns.FanoutDue(ctx); err != nil || n != 0 {
		t.Fatalf("повторная публикация: %d %v", n, err)
	}

	// Отправить оба письма через фейковый отправитель.
	for i := 0; i < 5; i++ {
		did, err := ns.ProcessOne(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !did {
			break
		}
	}
	msgs := rec.Messages()
	if len(msgs) != 2 {
		t.Fatalf("писем %d: %+v", len(msgs), msgs)
	}
	var sawRU, sawEN bool
	for _, msg := range msgs {
		if msg.ListUnsubscribe == "" || !strings.Contains(msg.ListUnsubscribe, "/account/notifications/unsubscribe?t=") {
			t.Fatalf("нет отписки: %+v", msg)
		}
		if !strings.Contains(msg.Text, "/anime/"+slug+"/episodes/") {
			t.Fatalf("нет ссылки на серию: %s", msg.Text)
		}
		switch msg.To {
		case "ru@example.com":
			sawRU = true
			if !strings.Contains(msg.Subject, "Новая серия") {
				t.Fatalf("RU тема: %s", msg.Subject)
			}
		case "en@example.com":
			sawEN = true
			if !strings.Contains(msg.Subject, "New episode") {
				t.Fatalf("EN тема: %s", msg.Subject)
			}
		default:
			t.Fatalf("неожиданный адресат %s", msg.To)
		}
	}
	if !sawRU || !sawEN {
		t.Fatal("нет RU или EN письма")
	}

	// Один раз на пару (зритель, серия).
	if _, err := ns.FanoutDue(ctx); err != nil {
		t.Fatal(err)
	}
	did, err := ns.ProcessOne(ctx)
	if err != nil || did {
		t.Fatalf("лишняя отправка: %v %v", did, err)
	}
	if len(rec.Messages()) != 2 {
		t.Fatalf("повторные письма: %d", len(rec.Messages()))
	}

	// Отписка по токену из письма.
	var tok string
	for _, msg := range rec.Messages() {
		if msg.To == "ru@example.com" {
			i := strings.Index(msg.ListUnsubscribe, "t=")
			tok = msg.ListUnsubscribe[i+2:]
		}
	}
	ok, _, _, err := ns.Unsubscribe(ctx, tok, true)
	if err != nil || !ok {
		t.Fatalf("отписка: %v %v", ok, err)
	}
	optedOut, _, err := ns.Prefs(ctx, ru)
	if err != nil || !optedOut {
		t.Fatalf("отказ: %v %v", optedOut, err)
	}
	on, err = ns.Followed(ctx, ru, aid)
	if err != nil || on {
		t.Fatalf("после unfollow всё ещё следит: %v %v", on, err)
	}

	// Смена адреса сбрасывает подтверждение (триггер).
	if _, err := m.owner.Exec(ctx, `UPDATE viewer_users SET email = 'ru2@example.com' WHERE id = $1`, ru); err != nil {
		t.Fatal(err)
	}
	var confirmed bool
	if err := m.owner.QueryRow(ctx, `SELECT email_confirmed_at IS NOT NULL FROM viewer_users WHERE id = $1`, ru).Scan(&confirmed); err != nil {
		t.Fatal(err)
	}
	if confirmed {
		t.Fatal("после смены адреса подтверждение не сброшено")
	}

}

func TestEpisodeNotifyWWFilter(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	rec := &mail.Recorder{}
	ns := &notify.Service{DB: m.app.DB, Mail: rec, BaseURL: "https://hp.example", MinInterval: time.Millisecond, Sleep: func(time.Duration) {}}
	m.app.OnEpisodePublished = ns.RecordRelease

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
	_, err := m.app.CreateRights(ctx, who, aid, manage.RightsInput{Basis: "own", Holder: "Владелец проекта",
		ContractRef: "JP only", Territories: "JP", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	uid := addViewer(t, m, "jp@example.com", "ru", true)
	if _, err := ns.ToggleFollow(ctx, uid, slug); err != nil {
		t.Fatal(err)
	}
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	n, err := ns.FanoutDue(ctx)
	if err != nil || n != 0 {
		t.Fatalf("права JP не должны давать письмо: %d %v", n, err)
	}
	if did, err := ns.ProcessOne(ctx); err != nil || did {
		t.Fatalf("отправка при JP: %v %v", did, err)
	}
}

func TestNotifyHookNilDoesNotEnqueue(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner"}
	grantRights(t, m)
	if _, err := m.owner.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	var aid int64
	if err := m.owner.QueryRow(ctx, `SELECT anime_id FROM episodes WHERE id = $1`, m.episode).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE anime SET status = 'published' WHERE id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM episode_notification_releases`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("без хука появилась запись рассылки: %d", n)
	}
}
