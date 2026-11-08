package migtest

import (
	"errors"
	"testing"

	"goanime/internal/manage"
)

// Выключатель публикации под ролью приложения (ADR 0020): перевод в published запрещён до транзакции,
// состояние и журнал не меняются; снятие эпизода и тайтла и отзыв прав работают с записью в журнал.
func TestPublicationSwitchAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	on := m.app
	off := m.app
	off.PublishOff = true
	rid := grantRights(t, m)
	var aid int64
	if err := m.owner.QueryRow(ctx, `SELECT anime_id FROM episodes WHERE id = $1`, m.episode).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	audit := func() (n int) {
		if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	status := func(table string, id int64) (s string) {
		q := map[string]string{
			"anime":    `SELECT status::text FROM anime WHERE id = $1`,
			"episodes": `SELECT status::text FROM episodes WHERE id = $1`,
		}[table]
		if err := m.owner.QueryRow(ctx, q, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// Снятие при выключенной публикации работает.
	if status("episodes", m.episode) != "published" {
		if err := on.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := off.SetEpisodePublished(ctx, who, m.episode, false); err != nil || status("episodes", m.episode) != "draft" {
		t.Fatalf("снятие эпизода: %v", err)
	}
	if err := off.SetAnimePublished(ctx, who, aid, false); err != nil || status("anime", aid) != "draft" {
		t.Fatalf("снятие тайтла: %v", err)
	}
	// Публикация — отказ, без изменений и журнала, даже при действующих правах.
	before := audit()
	if err := off.SetAnimePublished(ctx, who, aid, true); !errors.Is(err, manage.ErrPublishOff) || status("anime", aid) != "draft" {
		t.Fatalf("публикация тайтла: %v", err)
	}
	if err := off.SetEpisodePublished(ctx, who, m.episode, true); !errors.Is(err, manage.ErrPublishOff) || status("episodes", m.episode) != "draft" {
		t.Fatalf("публикация эпизода: %v", err)
	}
	if audit() != before {
		t.Fatal("запись в журнал при отказе")
	}
	// Отзыв прав не зависит от выключателя.
	if _, err := off.SetRightsState(ctx, who, rid, manage.RightsRevoke, "аварийное снятие"); err != nil {
		t.Fatalf("отзыв: %v", err)
	}
	if audit() != before+1 {
		t.Fatal("отзыв без журнала")
	}
	// Обычный сервис (выключатель снят) публикует тайтл.
	if err := on.SetAnimePublished(ctx, who, aid, true); err != nil || status("anime", aid) != "published" {
		t.Fatalf("публикация после снятия выключателя: %v", err)
	}
}
