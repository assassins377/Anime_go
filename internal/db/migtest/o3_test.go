package migtest

// L3 O3 (ADR 0028): выключатель публикации в БД — триггер для любой роли, журнал ручного SQL.

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/manage"
)

func sqlState(err error) string {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

func TestPublicationSwitchDB(t *testing.T) {
	m := newMediaEnv(t)
	ctx, who := m.ctx, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	mig := m.cli.DB.(*pgxpool.Pool)
	app := m.app.DB.(*pgxpool.Pool)
	grantRights(t, m)
	var aid int64
	if err := m.owner.QueryRow(ctx, `SELECT anime_id FROM episodes WHERE id = $1`, m.episode).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	audits := func(action string) (n int) {
		t.Helper()
		if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action = $1`, action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Приложение только читает выключатель.
	var on bool
	if err := app.QueryRow(ctx, `SELECT enabled FROM kill_switches WHERE name = 'publication'`).Scan(&on); err != nil || !on {
		t.Fatalf("app SELECT: %v %v", on, err)
	}
	denied(t, app, appRole, `UPDATE kill_switches SET enabled = false`, `DELETE FROM kill_switches`,
		`INSERT INTO kill_switches (name, enabled) VALUES ('publication', false)`, `TRUNCATE kill_switches`,
		`ALTER TABLE episodes DISABLE TRIGGER episodes_publication_guard`, `DROP TRIGGER anime_publication_guard ON anime`)
	// Строку нельзя удалить или добавить даже владельцу.
	for _, q := range []string{`DELETE FROM kill_switches`, `TRUNCATE kill_switches`, `INSERT INTO kill_switches (name, enabled) VALUES ('publication', true)`} {
		if _, err := mig.Exec(ctx, q); sqlState(err) != "HPP02" && sqlState(err) != "23505" {
			t.Fatalf("%s как мигратор: %v", q, err)
		}
	}

	// Выключение ручным SQL под мигратором: журнал с автором sql:<session_user>.
	if _, err := mig.Exec(ctx, `UPDATE kill_switches SET enabled = false WHERE name = 'publication'`); err != nil {
		t.Fatal(err)
	}
	var actor, by string
	if err := m.owner.QueryRow(ctx, `SELECT a.actor, k.changed_by FROM admin_audit_log a, kill_switches k WHERE a.action = 'kill_switch.publication_off' ORDER BY a.id DESC LIMIT 1`).Scan(&actor, &by); err != nil || actor[:4] != "sql:" || by != actor {
		t.Fatalf("журнал выключения: %q %q %v", actor, by, err)
	}

	// Выключено: приложение (APP_PUBLICATION=true) получает ErrPublishOff, журнал не пишется.
	before := audits("episode.publish")
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); !errors.Is(err, manage.ErrPublishOff) {
		t.Fatalf("app publish при выключенном в БД: %v", err)
	}
	if err := m.app.SetAnimePublished(ctx, who, aid, false); err != nil {
		t.Fatalf("снятие тайтла при выключенной публикации: %v", err)
	}
	if err := m.app.SetAnimePublished(ctx, who, aid, true); !errors.Is(err, manage.ErrPublishOff) {
		t.Fatalf("app publish тайтла: %v", err)
	}
	if audits("episode.publish") != before {
		t.Fatal("журнал публикации при отказе")
	}
	// Ручной SQL: мигратор и суперпользователь, UPDATE и INSERT — отказ HPP01.
	for name, p := range map[string]*pgxpool.Pool{"мигратор": mig, "суперпользователь": m.owner} {
		for _, q := range []struct {
			sql string
			arg int64
		}{
			{`UPDATE episodes SET status = 'published', published_at = now() WHERE id = $1`, m.episode},
			{`UPDATE anime SET status = 'published', published_at = now() WHERE id = $1`, aid},
			{`INSERT INTO anime (slug, title, kind, year, status, published_at) SELECT 'o3-sql', 'O3', 'tv', 2020, 'published', now() WHERE $1::bigint > 0`, aid},
			{`INSERT INTO episodes (anime_id, number, status, published_at) VALUES ($1, 9999, 'published', now())`, aid},
		} {
			if _, err := p.Exec(ctx, q.sql, q.arg); sqlState(err) != "HPP01" {
				t.Fatalf("%s: %s: %v", name, q.sql, err)
			}
		}
	}
	// Черновик вставляется; уже опубликованное остаётся, правка других полей работает.
	if _, err := mig.Exec(ctx, `INSERT INTO anime (slug, title, kind, year) VALUES ('o3-draft', 'O3', 'tv', 2020)`); err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Exec(ctx, `UPDATE anime SET title = title || ' ' WHERE status = 'published'`); err != nil {
		t.Fatalf("правка опубликованного: %v", err)
	}

	// Включение через путь bin/admin: автор из goanime.actor.
	tx, err := mig.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	q := db.New(tx)
	if err := q.SetAuditActor(ctx, "cli:tester"); err != nil {
		t.Fatal(err)
	}
	if n, err := q.SetKillSwitch(ctx, db.SetKillSwitchParams{Name: "publication", Enabled: true}); err != nil || n != 1 {
		t.Fatalf("включение: %d %v", n, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.owner.QueryRow(ctx, `SELECT actor FROM admin_audit_log WHERE action = 'kill_switch.publication_on' ORDER BY id DESC LIMIT 1`).Scan(&actor); err != nil || actor != "cli:tester" {
		t.Fatalf("автор включения: %q %v", actor, err)
	}

	sqlBefore := audits("sql.episode_publish") // сид под мигратором вставляет опубликованное — тоже в журнале
	// Включено: приложение публикует и пишет журнал само (без строки sql.*); ручной SQL — журнал sql.*.
	if err := m.app.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	if err := m.app.SetAnimePublished(ctx, who, aid, true); err != nil {
		t.Fatal(err)
	}
	if audits("episode.publish") != before+1 || audits("sql.episode_publish") != sqlBefore {
		t.Fatalf("журнал приложения: %d sql=%d/%d", audits("episode.publish"), audits("sql.episode_publish"), sqlBefore)
	}
	if _, err := mig.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Exec(ctx, `UPDATE episodes SET status = 'published', published_at = now() WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	var cu string
	if err := m.owner.QueryRow(ctx, `SELECT details->>'current_user' FROM admin_audit_log WHERE action = 'sql.episode_publish' AND object_id = $1 ORDER BY id DESC LIMIT 1`, m.episode).Scan(&cu); err != nil || cu != migratorRole || audits("sql.episode_unpublish") < 1 {
		t.Fatalf("журнал ручного SQL: %q %v", cu, err)
	}
	if audits("sql.anime_unpublish") != 0 || audits("anime.unpublish") != 1 {
		t.Fatal("снятие тайтла приложением записано как ручной SQL")
	}
}

// TestPublicationSwitchResidual — остаточный риск из ADR 0028, проверенный как есть: владелец схемы может
// отключить триггер (DDL), рантайм-роль — нет. Если это перестанет быть так, ADR нужно обновить.
func TestPublicationSwitchResidual(t *testing.T) {
	m := newMediaEnv(t)
	mig := m.cli.DB.(*pgxpool.Pool)
	if _, err := mig.Exec(m.ctx, `ALTER TABLE episodes DISABLE TRIGGER episodes_publication_guard`); err != nil {
		t.Fatalf("ожидалось: владелец может отключить триггер (остаточный риск ADR 0028): %v", err)
	}
	if _, err := mig.Exec(m.ctx, `ALTER TABLE episodes ENABLE TRIGGER episodes_publication_guard`); err != nil {
		t.Fatal(err)
	}
}
