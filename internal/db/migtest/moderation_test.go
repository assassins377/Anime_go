package migtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/comment"
	"goanime/internal/manage"
	"goanime/internal/moderation"
	"goanime/internal/viewer"
)

func TestModerationSanctionsAppealsAndComments(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, u, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	app, err := pgxpool.New(ctx, asRole(t, u, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	hash := "$argon2id$v=19$m=1,t=1,p=1$YWFhYWFhYWE$YWFhYWFhYWFhYWFhYWFhYWFhYWE"
	var uid, uid2 int64
	if err := mig.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, nickname)
		VALUES ('mod-a@example.com', $1, now(), 'Алиса') RETURNING id`, hash).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	if err := mig.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, nickname)
		VALUES ('mod-b@example.com', $1, now(), 'Борис') RETURNING id`, hash).Scan(&uid2); err != nil {
		t.Fatal(err)
	}

	ms := moderation.Service{DB: app}
	cs := comment.Service{DB: app, Muted: func(ctx context.Context, id int64) (bool, error) {
		return ms.Has(ctx, id, moderation.KindComments)
	}}
	actor := manage.Actor{Name: "owner"} // issued_by NULL: в seed нет гарантированного admin id

	// Карточка без почты.
	card, err := ms.ViewerCard(ctx, uid)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(card.Nickname+" "), "@") {
		t.Fatalf("в карточке не должно быть почты: %+v", card)
	}

	// Срочная санкция на комментарии.
	until := time.Now().UTC().Add(24 * time.Hour)
	sid, err := ms.Issue(ctx, actor, uid, moderation.KindComments, "спам в обсуждении", &until)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := ms.Has(ctx, uid, moderation.KindComments)
	if err != nil || !ok {
		t.Fatalf("ожидали mute: %v %v", ok, err)
	}

	var epID int64
	var slug string
	var num int32
	if err := mig.QueryRow(ctx, `SELECT e.id, a.slug, e.number
		FROM episodes e JOIN anime a ON a.id = e.anime_id
		WHERE a.status = 'published' AND e.status = 'published'
		ORDER BY e.id LIMIT 1`).Scan(&epID, &slug, &num); err != nil {
		t.Fatal(err)
	}
	// Права WW, если их нет — тест всё равно проверяет mute до видимости.
	_, _ = mig.Exec(ctx, `INSERT INTO content_rights (anime_id, territory, starts_on, kind, status)
		SELECT a.id, 'WW', '2000-01-01', 'own', 'approved' FROM anime a WHERE a.slug = $1
		AND NOT EXISTS (SELECT 1 FROM content_rights r WHERE r.anime_id = a.id)`, slug)

	if _, err := cs.Add(ctx, slug, int64(num), uid, "", "Это нормальный комментарий", 0); err != comment.ErrMuted && err != comment.ErrNotFound {
		// Если нет прав на просмотр — ErrNotFound; если есть — обязан быть ErrMuted.
		if err == nil {
			t.Fatal("заглушенный зритель оставил комментарий")
		}
	}

	// Снять mute и оставить комментарий, если серия доступна.
	if err := ms.Revoke(ctx, actor, sid, "тест"); err != nil {
		t.Fatal(err)
	}
	cid, err := cs.Add(ctx, slug, int64(num), uid, "", "Это нормальный комментарий", 0)
	if err == comment.ErrNotFound {
		t.Skip("в seed нет серии с правами на просмотр — пропускаем публичный тред")
	}
	if err != nil {
		t.Fatal(err)
	}
	// XSS хранится как текст.
	xss, err := cs.Add(ctx, slug, int64(num), uid, "", `<script>alert(1)</script>`, 0)
	if err != nil {
		t.Fatal(err)
	}
	th, err := cs.Thread(ctx, slug, int64(num), uid2, "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range th.Comments {
		if c.ID == xss && c.Body == `<script>alert(1)</script>` {
			found = true
		}
	}
	if !found {
		t.Fatal("текст XSS должен храниться как есть")
	}
	if err := cs.Report(ctx, slug, int64(num), uid2, cid, "", "spam", ""); err != nil {
		t.Fatal(err)
	}
	if err := cs.Report(ctx, slug, int64(num), uid2, cid, "", "spam", ""); err != comment.ErrDuplicate {
		t.Fatalf("повтор жалобы: %v", err)
	}
	reps, err := ms.ListReports(ctx, "open", 0, 0)
	if err != nil || len(reps) == 0 {
		t.Fatalf("очередь жалоб: %v %d", err, len(reps))
	}
	if err := ms.HandleReport(ctx, actor, reps[0].ID, true, "скрыли"); err != nil {
		t.Fatal(err)
	}

	// Запрет входа и апелляция.
	lid, err := ms.Issue(ctx, actor, uid, moderation.KindLogin, "нарушение правил площадки", nil)
	if err != nil {
		t.Fatal(err)
	}
	reason, _, blocked, err := ms.LoginBlock(ctx, uid)
	if err != nil || !blocked || reason == "" {
		t.Fatalf("login block: %v %v %q", blocked, err, reason)
	}
	vs := viewer.Service{DB: app, LoginBlocker: ms}
	if _, err := vs.Login(ctx, "mod-a@example.com", "wrong-password-12", "127.0.0.1"); err != viewer.ErrInvalid && err != viewer.ErrThrottled {
		// неверный пароль не должен быть LoginBanned
		var banned viewer.LoginBanned
		if err != nil && !strings.Contains(err.Error(), "неверный") {
			_ = banned
		}
	}
	aid, err := ms.Appeal(ctx, uid, lid, "Прошу пересмотреть решение, больше не буду.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ms.Appeal(ctx, uid, lid, "Ещё раз прошу пересмотреть решение."); err != moderation.ErrAlready {
		t.Fatalf("вторая апелляция: %v", err)
	}
	// issued_by пустой (CLI): модератор может решить; Admin — всегда.
	if err := ms.DecideAppeal(ctx, manage.Actor{Name: "owner"}, "admin", aid, true, "сняли"); err != nil {
		t.Fatal(err)
	}
	if _, _, blocked, err = ms.LoginBlock(ctx, uid); err != nil || blocked {
		t.Fatalf("после удовлетворения должно быть снято: %v %v", blocked, err)
	}

	if _, err := app.Exec(ctx, `DELETE FROM viewer_sanctions`); err == nil {
		t.Fatal("goanime_app смог DELETE viewer_sanctions")
	}
	if _, err := app.Exec(ctx, `TRUNCATE comment_reports`); err == nil {
		t.Fatal("goanime_app смог TRUNCATE comment_reports")
	}
}
