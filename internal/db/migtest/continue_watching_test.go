package migtest

import (
	"context"
	"strings"
	"testing"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/viewer"

	"github.com/jackc/pgx/v5/pgxpool"
)

// TestContinueWatchingAsAppRole — ADR 0030: выборка незавершённых серий и настройки
// под ролью приложения; чужой прогресс, черновики, отзыв прав и чужая территория не видны.
func TestContinueWatchingAsAppRole(t *testing.T) {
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
	hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
	var uidA, uidB int64
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('cont-a@example.com', $1, now()) RETURNING id`, hash).Scan(&uidA); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('cont-b@example.com', $1, now()) RETURNING id`, hash).Scan(&uidB); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', '2020-01-01', 'approved')`, aid); err != nil {
		t.Fatal(err)
	}

	list := func(uid int64, country string) []int64 {
		t.Helper()
		rows, err := q.ListContinueWatching(ctx, db.ListContinueWatchingParams{UserID: uid, Country: country, Lim: viewer.ContinueLimit})
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]int64, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.EpisodeID)
		}
		return ids
	}
	has := func(ids []int64, want int64) bool {
		for _, id := range ids {
			if id == want {
				return true
			}
		}
		return false
	}
	save := func(uid, episode int64, pos, dur int32, country string) {
		t.Helper()
		if _, err := q.UpsertWatchProgress(ctx, db.UpsertWatchProgressParams{UserID: uid, EpisodeID: episode, PositionSec: pos, DurationSec: dur, Country: country}); err != nil {
			t.Fatal(err)
		}
	}

	save(uidA, ep, 120, 1440, "")
	if ids := list(uidA, ""); !has(ids, ep) {
		t.Fatalf("A не видит свою незавершённую серию: %v", ids)
	}
	if ids := list(uidB, ""); has(ids, ep) {
		t.Fatalf("B видит прогресс A: %v", ids)
	}

	// Слишком мало просмотрено и досмотренная серия — не в блоке.
	if _, err := app.Exec(ctx, `UPDATE viewer_watch_progress SET position_sec = 9, duration_sec = 1440 WHERE user_id = $1 AND episode_id = $2`, uidA, ep); err != nil {
		t.Fatal(err)
	}
	if ids := list(uidA, ""); has(ids, ep) {
		t.Fatal("позиция < 10 с в блоке")
	}
	if _, err := app.Exec(ctx, `UPDATE viewer_watch_progress SET position_sec = 1420 WHERE user_id = $1 AND episode_id = $2`, uidA, ep); err != nil {
		t.Fatal(err)
	}
	if ids := list(uidA, ""); has(ids, ep) {
		t.Fatal("досмотренная серия в блоке")
	}
	if _, err := app.Exec(ctx, `UPDATE viewer_watch_progress SET position_sec = 120 WHERE user_id = $1 AND episode_id = $2`, uidA, ep); err != nil {
		t.Fatal(err)
	}

	// Черновик не всплывает.
	if _, err := owner.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, ep); err != nil {
		t.Fatal(err)
	}
	if ids := list(uidA, ""); has(ids, ep) {
		t.Fatal("черновик в блоке")
	}
	if _, err := owner.Exec(ctx, `UPDATE episodes SET status = 'published', published_at = now() WHERE id = $1`, ep); err != nil {
		t.Fatal(err)
	}

	// Отзыв прав закрывает блок сразу.
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET state = 'revoked' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if ids := list(uidA, ""); has(ids, ep) {
		t.Fatal("отозванные права в блоке")
	}
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET state = 'approved', territories = 'JP' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if ids := list(uidA, "US"); has(ids, ep) {
		t.Fatal("чужая территория в блоке")
	}
	if ids := list(uidA, "JP"); !has(ids, ep) {
		t.Fatal("своя территория не в блоке")
	}
	if ids := list(uidA, ""); has(ids, ep) {
		t.Fatal("неизвестная страна увидела JP-права")
	}

	// Настройки: колонки по умолчанию true, приложение может их менять.
	var remember, show bool
	if err := app.QueryRow(ctx, `SELECT remember_progress, show_continue_watching FROM viewer_users WHERE id = $1`, uidA).Scan(&remember, &show); err != nil || !remember || !show {
		t.Fatalf("defaults: %v %v %v", remember, show, err)
	}
	n, err := q.UpdateViewerWatchPrefs(ctx, db.UpdateViewerWatchPrefsParams{ID: uidA, RememberProgress: false, ShowContinueWatching: false})
	if err != nil || n != 1 {
		t.Fatalf("update prefs: %d %v", n, err)
	}
	if err := app.QueryRow(ctx, `SELECT remember_progress, show_continue_watching FROM viewer_users WHERE id = $1`, uidA).Scan(&remember, &show); err != nil || remember || show {
		t.Fatalf("after update: %v %v %v", remember, show, err)
	}
	var rememberB, showB bool
	if err := app.QueryRow(ctx, `SELECT remember_progress, show_continue_watching FROM viewer_users WHERE id = $1`, uidB).Scan(&rememberB, &showB); err != nil || !rememberB || !showB {
		t.Fatal("обновление A задело B")
	}

	// «Убрать»: скрывает только свою карточку; прогресс остаётся; новое сохранение возвращает её.
	nHide, err := q.HideContinueWatching(ctx, db.HideContinueWatchingParams{UserID: uidA, EpisodeID: ep})
	if err != nil || nHide != 1 {
		t.Fatalf("hide A: %d %v", nHide, err)
	}
	if ids := list(uidA, "JP"); has(ids, ep) {
		t.Fatal("скрытая карточка осталась")
	}
	var pos int32
	var hidden bool
	if err := app.QueryRow(ctx, `SELECT position_sec, continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, uidA, ep).Scan(&pos, &hidden); err != nil || pos != 120 || !hidden {
		t.Fatalf("прогресс после скрытия: pos=%d hidden=%v err=%v", pos, hidden, err)
	}
	hist, err := q.ListWatchHistory(ctx, db.ListWatchHistoryParams{UserID: uidA, Lim: viewer.HistoryLimit})
	if err != nil || len(hist) == 0 || hist[0].EpisodeID != ep {
		t.Fatalf("история после скрытия: %+v %v", hist, err)
	}
	// Колоночный грант: скрытие можно, чужие колонки — нет.
	if _, err := app.Exec(ctx, `UPDATE viewer_watch_progress SET user_id = user_id WHERE user_id = $1`, uidA); err == nil {
		t.Fatal("приложение обновило user_id")
	}
	save(uidA, ep, 120, 1440, "JP")
	if err := app.QueryRow(ctx, `SELECT continue_hidden_at IS NOT NULL FROM viewer_watch_progress WHERE user_id = $1 AND episode_id = $2`, uidA, ep).Scan(&hidden); err != nil || hidden {
		t.Fatalf("флаг не сброшен после сохранения: hidden=%v err=%v", hidden, err)
	}
	if ids := list(uidA, "JP"); !has(ids, ep) {
		t.Fatal("карточка не вернулась после нового просмотра")
	}
	save(uidB, ep, 200, 1440, "JP")
	nHide, err = q.HideContinueWatching(ctx, db.HideContinueWatchingParams{UserID: uidA, EpisodeID: ep})
	if err != nil || nHide != 1 {
		t.Fatalf("hide A again: %d %v", nHide, err)
	}
	if ids := list(uidB, "JP"); !has(ids, ep) {
		t.Fatal("скрытие A задело B")
	}
	nHide, err = q.HideContinueWatching(ctx, db.HideContinueWatchingParams{UserID: uidA, EpisodeID: other})
	if err != nil || nHide != 0 {
		t.Fatalf("скрытие чужой/отсутствующей строки: %d %v", nHide, err)
	}
}
