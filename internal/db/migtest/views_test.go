package migtest

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/home"
	"goanime/internal/trending"
)

func TestTrendingViewsAsAppRole(t *testing.T) {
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
	svc := trending.Service{Q: q}
	key := bytesRepeat(0x5a, 32)

	// Два опубликованных тайтла из seed + права и HLS.
	type title struct{ anime, ep int64 }
	var ww, jp title
	rows, err := owner.Query(ctx, `SELECT a.id, e.id FROM anime a JOIN episodes e ON e.anime_id = a.id
		WHERE a.status = 'published' AND e.status = 'published' AND e.number = 1 ORDER BY a.id LIMIT 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []title
	for rows.Next() {
		var x title
		if err := rows.Scan(&x.anime, &x.ep); err != nil {
			t.Fatal(err)
		}
		got = append(got, x)
	}
	if len(got) < 2 {
		t.Fatal("в seed меньше двух опубликованных тайтлов")
	}
	ww, jp = got[0], got[1]
	hls := func(ep int64, tag string) {
		t.Helper()
		if _, err := owner.Exec(ctx, `INSERT INTO media_sources (episode_id, storage_key, size_bytes, container, hls_key, hls_profiles, hls_bytes, hls_at)
			VALUES ($1, $2, 1048576, 'mp4', $3, '480p', 8, now())`, ep, strings.Repeat(tag, 32)[:32], strings.Repeat(tag, 32)[:32]); err != nil {
			t.Fatal(err)
		}
	}
	hls(ww.ep, "a")
	hls(jp.ep, "b")
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', 'stream', '2020-01-01', 'approved')`, ww.anime); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'JP', 'stream', '2020-01-01', 'approved')`, jp.anime); err != nil {
		t.Fatal(err)
	}

	h1 := trending.Hash(key, trending.TodayUTC(), 11)
	h2 := trending.Hash(key, trending.TodayUTC(), 12)
	playable, recorded, err := svc.Record(ctx, ww.ep, "US", h1)
	if err != nil || !playable || !recorded {
		t.Fatalf("WW/US первый: playable=%v recorded=%v err=%v", playable, recorded, err)
	}
	playable, recorded, err = svc.Record(ctx, ww.ep, "US", h1)
	if err != nil || !playable || recorded {
		t.Fatalf("повтор за сутки не должен засчитаться: playable=%v recorded=%v err=%v", playable, recorded, err)
	}
	playable, recorded, err = svc.Record(ctx, ww.ep, "US", h2)
	if err != nil || !playable || !recorded {
		t.Fatalf("второй зритель: playable=%v recorded=%v err=%v", playable, recorded, err)
	}
	// JP-тайтл нельзя смотреть из US.
	playable, recorded, err = svc.Record(ctx, jp.ep, "US", h1)
	if err != nil || playable || recorded {
		t.Fatalf("JP из US: playable=%v recorded=%v err=%v", playable, recorded, err)
	}
	playable, recorded, err = svc.Record(ctx, jp.ep, "JP", h1)
	if err != nil || !playable || !recorded {
		t.Fatalf("JP из JP: playable=%v recorded=%v err=%v", playable, recorded, err)
	}

	us, err := q.ListTrendingAnime(ctx, db.ListTrendingAnimeParams{Days: trending.PeriodDays, Country: "US", Lim: 6})
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 1 || us[0].ID != ww.anime || us[0].Views != 2 {
		t.Fatalf("тренд US: %+v", us)
	}
	jpl, err := q.ListTrendingAnime(ctx, db.ListTrendingAnimeParams{Days: trending.PeriodDays, Country: "JP", Lim: 6})
	if err != nil {
		t.Fatal(err)
	}
	if len(jpl) != 2 {
		t.Fatalf("тренд JP: %d", len(jpl))
	}
	if jpl[0].ID != ww.anime || jpl[0].Views != 2 || jpl[1].ID != jp.anime || jpl[1].Views != 1 {
		t.Fatalf("порядок JP: %+v", jpl)
	}

	hs := home.Service{Q: q, Trending: true}
	homeUS, err := hs.Load(ctx, "US")
	if err != nil {
		t.Fatal(err)
	}
	if !homeUS.FeaturedAuto || homeUS.FeaturedFallback || len(homeUS.Featured) != 1 || homeUS.Featured[0].Badge != "ТОП-1" {
		t.Fatalf("главная US: %+v", homeUS)
	}
	homeUS2, err := hs.Load(ctx, "DE") // нет просмотров DE-доступных? WW доступен везде, JP — нет
	if err != nil {
		t.Fatal(err)
	}
	if len(homeUS2.Featured) != 1 || homeUS2.FeaturedFallback {
		t.Fatalf("главная DE (WW): %+v", homeUS2.Featured)
	}

	// Черновик не попадает. Удаляем просмотры — запасной список.
	if _, err := owner.Exec(ctx, `DELETE FROM anime_view_events; DELETE FROM anime_view_daily`); err != nil {
		t.Fatal(err)
	}
	fb, err := hs.Load(ctx, "US")
	if err != nil {
		t.Fatal(err)
	}
	if !fb.FeaturedAuto || !fb.FeaturedFallback || len(fb.Featured) == 0 {
		t.Fatalf("запасной список: auto=%v fallback=%v n=%d", fb.FeaturedAuto, fb.FeaturedFallback, len(fb.Featured))
	}
	for _, c := range fb.Featured {
		if c.Badge != "" {
			t.Fatalf("бейдж в запасном списке: %+v", c)
		}
		if c.ID == jp.anime {
			t.Fatal("JP-тайтл в запасном списке для US")
		}
	}

	fbJP, err := hs.Load(ctx, "JP")
	if err != nil {
		t.Fatal(err)
	}
	seenJP := false
	for _, c := range fbJP.Featured {
		if c.ID == jp.anime {
			seenJP = true
		}
	}
	if !seenJP {
		t.Fatal("в запасном списке JP должен быть тайтл с правом JP")
	}

	// Сырые события старше 30 дней удаляются; агрегаты — старше 90 (ADR 0060).
	if _, err := owner.Exec(ctx, `INSERT INTO anime_view_events (anime_id, viewed_on, viewer_hash)
		VALUES ($1, (now() AT TIME ZONE 'UTC')::date - 31, $2)`, ww.anime, bytesRepeat(0x11, 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO anime_view_daily (anime_id, day, views)
		VALUES ($1, (now() AT TIME ZONE 'UTC')::date - 31, 9)
		ON CONFLICT (anime_id, day) DO UPDATE SET views = 9`, ww.anime); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO anime_view_daily (anime_id, day, views)
		VALUES ($1, (now() AT TIME ZONE 'UTC')::date - 91, 3)`, ww.anime); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO anime_view_daily (anime_id, day, views)
		VALUES ($1, (now() AT TIME ZONE 'UTC')::date, 2)
		ON CONFLICT (anime_id, day) DO UPDATE SET views = 2`, ww.anime); err != nil {
		t.Fatal(err)
	}
	ev, daily, err := svc.Purge(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ev < 1 || daily < 1 {
		t.Fatalf("purge: events=%d daily=%d", ev, daily)
	}
	var leftEv, leftOld, leftMid int
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_view_events`).Scan(&leftEv); err != nil {
		t.Fatal(err)
	}
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_view_daily WHERE day < (now() AT TIME ZONE 'UTC')::date - 90`).Scan(&leftOld); err != nil {
		t.Fatal(err)
	}
	if err := app.QueryRow(ctx, `SELECT count(*) FROM anime_view_daily WHERE day = (now() AT TIME ZONE 'UTC')::date - 31`).Scan(&leftMid); err != nil {
		t.Fatal(err)
	}
	if leftOld != 0 {
		t.Fatalf("агрегаты старше 90 дней остались: %d", leftOld)
	}
	if leftMid != 1 {
		t.Fatalf("агрегат за 31 день должен сохраниться: %d", leftMid)
	}
}

func bytesRepeat(b byte, n int) []byte {
	s := make([]byte, n)
	for i := range s {
		s[i] = b
	}
	return s
}
