package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/manage"
)

// TestGeoRightsAsAppRole — ADR 0022 на настоящей БД под goanime_app: просмотр (PlayableHLS) и сохранение
// прогресса (UpsertWatchProgress) разрешены, только если действующая запись прав покрывает страну
// зрителя или весь мир (WW). Неизвестная страна ("") — только WW. Публикация (episode_rights_ok) от
// страны не зависит.
func TestGeoRightsAsAppRole(t *testing.T) {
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
	ms := manage.Service{DB: app}

	var ep, aid, other int64
	if err := owner.QueryRow(ctx, `SELECT e.id, e.anime_id FROM episodes e JOIN anime a ON a.id = e.anime_id
		WHERE e.status = 'published' AND a.status = 'published' ORDER BY e.id LIMIT 1`).Scan(&ep, &aid); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `SELECT id FROM episodes WHERE anime_id = $1 AND id <> $2 AND status = 'published' ORDER BY id LIMIT 1`, aid, ep).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO media_sources (episode_id, storage_key, size_bytes, container, hls_key, hls_profiles, hls_bytes, hls_at)
		VALUES ($1, $2, 1048576, 'mp4', $3, '480p', 8, now())`, ep, strings.Repeat("c", 32), strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	var uid int64
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at)
		VALUES ('geo@example.com', $1, now()) RETURNING id`, "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g").Scan(&uid); err != nil {
		t.Fatal(err)
	}
	reset := func() {
		t.Helper()
		if _, err := owner.Exec(ctx, `DELETE FROM content_rights WHERE anime_id = $1`, aid); err != nil {
			t.Fatal(err)
		}
	}
	right := func(episode *int64, terr, state, from, until string) {
		t.Helper()
		var vu any
		if until != "" {
			vu = until
		}
		if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, episode_id, basis, holder, contract_ref, territories, valid_from, valid_until, state)
			VALUES ($1, $2, 'own', 'Владелец', 'исходники', $3, $4::date, $5::date, $6)`, aid, episode, terr, from, vu, state); err != nil {
			t.Fatal(err)
		}
	}
	rightUses := func(uses string) {
		t.Helper()
		if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
			VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', $2, '2020-01-01', 'approved')`, aid, uses); err != nil {
			t.Fatal(err)
		}
	}
	can := func(country string) bool {
		t.Helper()
		_, err := ms.PlayableHLS(ctx, ep, country)
		if err != nil && !errors.Is(err, manage.ErrNotFound) {
			t.Fatal(err)
		}
		n, err2 := db.New(app).UpsertWatchProgress(ctx, db.UpsertWatchProgressParams{UserID: uid, EpisodeID: ep, PositionSec: 10, DurationSec: 100, Country: country})
		if err2 != nil {
			t.Fatal(err2)
		}
		if (err == nil) != (n == 1) {
			t.Fatalf("%q: просмотр (%v) и прогресс (%d) расходятся", country, err, n)
		}
		return err == nil
	}
	published := func() bool {
		ok, err := db.New(app).EpisodeRightsOK(ctx, ep)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	type want map[string]bool
	cases := []struct {
		name  string
		setup func()
		want  want
		pub   bool
	}{
		{"нет прав", func() {}, want{"": false, "JP": false}, false},
		{"WW", func() { right(nil, "WW", "approved", "2020-01-01", "") },
			want{"": true, "JP": true, "US": true}, true},
		{"только JP", func() { right(nil, "JP", "approved", "2020-01-01", "") },
			want{"JP": true, "": false, "US": false, "WW": false, "jp": false, "JP,US": false, "J%": false}, true},
		{"RU,KZ на эпизод", func() { right(&ep, "RU,KZ", "approved", "2020-01-01", "") },
			want{"RU": true, "KZ": true, "JP": false, "": false}, true},
		{"JP на другой эпизод", func() { right(&other, "JP", "approved", "2020-01-01", "") },
			want{"JP": false, "": false}, false},
		{"JP истекло", func() { right(nil, "JP", "approved", "2020-01-01", "2021-01-01") },
			want{"JP": false}, false},
		{"WW истекло", func() { right(nil, "WW", "approved", "2020-01-01", "2021-01-01") },
			want{"": false, "JP": false}, false},
		{"JP ещё не началось", func() { right(nil, "JP", "approved", "2999-01-01", "") },
			want{"JP": false}, false},
		{"JP отозвано, WW ожидает", func() {
			right(nil, "JP", "revoked", "2020-01-01", "")
			right(nil, "WW", "pending", "2020-01-01", "")
		}, want{"JP": false, "": false}, false},
		{"код XX (не страна) — ни для кого", func() { right(nil, "XX", "approved", "2020-01-01", "") },
			want{"XX": false, "": false, "JP": false}, true},
		{"JP и WW: WW покрывает всех", func() {
			right(nil, "JP", "approved", "2020-01-01", "")
			right(&ep, "WW", "approved", "2020-01-01", "")
		}, want{"": true, "US": true}, true},
		// ADR 0025: права без способа stream не дают ни просмотра, ни публикации.
		{"WW только promo", func() { rightUses("promo") }, want{"": false, "JP": false}, false},
		{"WW download,promo", func() { rightUses("download,promo") }, want{"": false, "JP": false}, false},
		{"WW promo,stream", func() { rightUses("promo,stream") }, want{"": true, "JP": true}, true},
	}
	for _, c := range cases {
		reset()
		c.setup()
		for country, w := range c.want {
			if got := can(country); got != w {
				t.Errorf("%s: страна %q: %v, ждали %v", c.name, country, got, w)
			}
		}
		if got := published(); got != c.pub {
			t.Errorf("%s: episode_rights_ok=%v, ждали %v (публикация не зависит от страны)", c.name, got, c.pub)
		}
	}
	// Отзыв действует сразу: следующая проверка уже отказывает.
	reset()
	right(nil, "JP", "approved", "2020-01-01", "")
	if !can("JP") {
		t.Fatal("JP до отзыва")
	}
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET state = 'revoked' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if can("JP") {
		t.Fatal("после отзыва просмотр остался")
	}
}
