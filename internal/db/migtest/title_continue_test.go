package migtest

import (
	"context"
	"strings"
	"testing"
	"time"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/viewer"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestTitleContinueAndClearAsAppRole — ADR 0044: выборка прогресса тайтла и очистка только своих строк.
func TestTitleContinueAndClearAsAppRole(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	owner, err := pgxpool.New(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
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
	q := db.New(app)

	var ep1, ep2, aid int64
	var slug string
	if err := owner.QueryRow(ctx, `SELECT e.id, e.anime_id, a.slug FROM episodes e JOIN anime a ON a.id = e.anime_id
		WHERE e.status = 'published' AND a.status = 'published' ORDER BY e.anime_id, e.number, e.id`).Scan(&ep1, &aid, &slug); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `SELECT id FROM episodes WHERE anime_id = $1 AND id <> $2 AND status = 'published' ORDER BY number, id LIMIT 1`, aid, ep1).Scan(&ep2); err != nil {
		t.Fatal(err)
	}
	for i, ep := range []int64{ep1, ep2} {
		key := strings.Repeat(string(rune('a'+i)), 32)
		if _, err := owner.Exec(ctx, `INSERT INTO media_sources (episode_id, storage_key, size_bytes, container, hls_key, hls_profiles, hls_bytes, hls_at)
			VALUES ($1, $2, 1048576, 'mp4', $3, '480p', 8, now())`, ep, key, strings.Repeat(string(rune('c'+i)), 32)); err != nil {
			t.Fatal(err)
		}
	}
	hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	var uidA, uidB int64
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('title-a@example.com', $1, now()) RETURNING id`, hash).Scan(&uidA); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('title-b@example.com', $1, now()) RETURNING id`, hash).Scan(&uidB); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', '2020-01-01', 'approved')`, aid); err != nil {
		t.Fatal(err)
	}

	ins := func(uid, ep int64, pos, dur int, at time.Time) {
		t.Helper()
		if _, err := owner.Exec(ctx, `INSERT INTO viewer_watch_progress (user_id, episode_id, position_sec, duration_sec, updated_at)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (user_id, episode_id) DO UPDATE SET position_sec = EXCLUDED.position_sec, duration_sec = EXCLUDED.duration_sec, updated_at = EXCLUDED.updated_at`,
			uid, ep, pos, dur, at); err != nil {
			t.Fatal(err)
		}
	}
	pick := func(uid int64) viewer.TitleContinue {
		t.Helper()
		rows, err := q.ListPlayableAnimeProgress(ctx, db.ListPlayableAnimeProgressParams{UserID: uid, Slug: slug, Country: "RU"})
		if err != nil {
			t.Fatal(err)
		}
		out := make([]viewer.EpisodeProgress, 0, len(rows))
		for _, r := range rows {
			ep := viewer.EpisodeProgress{EpisodeID: r.EpisodeID, Number: int(r.EpisodeNumber), Has: r.UpdatedAt.Valid}
			if r.PositionSec.Valid {
				ep.Position = int(r.PositionSec.Int32)
			}
			if r.DurationSec.Valid {
				ep.Duration = int(r.DurationSec.Int32)
			}
			if r.UpdatedAt.Valid {
				ep.Updated = r.UpdatedAt.Time
			}
			out = append(out, ep)
		}
		return viewer.PickTitleContinue(out)
	}

	t0 := time.Now().UTC().Add(-time.Hour)
	t1 := time.Now().UTC()
	ins(uidA, ep1, 120, 1000, t0)
	got := pick(uidA)
	if !got.Show || got.EpisodeID != ep1 || got.Position != 120 {
		t.Fatalf("середина: %+v (ep1=%d)", got, ep1)
	}

	ins(uidA, ep1, 900, 1000, t1)
	got = pick(uidA)
	if !got.Show || got.EpisodeID != ep2 || got.Position != 0 {
		t.Fatalf("следующая: %+v (ep2=%d)", got, ep2)
	}

	ins(uidB, ep1, 50, 1000, t1)
	n, err := q.ClearWatchHistoryForAnime(ctx, db.ClearWatchHistoryForAnimeParams{UserID: uidA, Slug: slug})
	if err != nil || n == 0 {
		t.Fatalf("очистка A: n=%d err=%v", n, err)
	}
	got = pick(uidA)
	if got.Show || got.Found {
		t.Fatalf("после очистки A: %+v", got)
	}
	got = pick(uidB)
	if !got.Show || got.EpisodeID != ep1 || got.Position != 50 {
		t.Fatalf("задет B: %+v", got)
	}

	// Без прав в стране — пустая выборка (серии не играемые).
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET territories = 'JP' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	ins(uidB, ep1, 50, 1000, t1)
	rows, err := q.ListPlayableAnimeProgress(ctx, db.ListPlayableAnimeProgressParams{UserID: uidB, Slug: slug, Country: "RU"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("чужая территория: %d строк", len(rows))
	}
}
