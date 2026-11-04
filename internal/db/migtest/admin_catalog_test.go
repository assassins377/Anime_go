package migtest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/manage"
)

// TestAdminCatalogAsAppRole: вся админка каталога работает под goanime_app, каждое изменение пишется
// в журнал той же транзакцией, журнал нельзя изменить ни рантайм-ролью, ни владельцем (ADR 0007).
func TestAdminCatalogAsAppRole(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	svc := manage.Service{DB: app}
	who := manage.Actor{ID: 7, Name: "owner", IP: "192.0.2.1"}
	in := manage.AnimeInput{Slug: "test-show", Title: "Тест", Synopsis: "Описание\nв две строки", Kind: "tv", Year: "2021", AgeRating: "18+", ReleaseStatus: "ongoing"}

	if _, err := svc.CreateAnime(ctx, who, manage.AnimeInput{Slug: "Bad Slug", Kind: "x", Year: "1800"}); err == nil {
		t.Fatal("неверные поля приняты")
	} else {
		var bad manage.Invalid
		if !errors.As(err, &bad) || len(bad) < 5 {
			t.Fatalf("ошибки полей: %v", err)
		}
	}
	id, err := svc.CreateAnime(ctx, who, in)
	if err != nil {
		t.Fatalf("создание под %s: %v", appRole, err)
	}
	if _, err := svc.CreateAnime(ctx, who, in); !errors.Is(err, manage.ErrConflict) {
		t.Fatalf("повтор слага: %v", err)
	}
	in.Title = "Тест 2"
	if err := svc.UpdateAnime(ctx, who, id, in); err != nil {
		t.Fatalf("правка: %v", err)
	}
	if err := svc.UpdateAnime(ctx, who, id, in); err != nil { // без изменений — без записи в журнал
		t.Fatal(err)
	}
	// «Другие названия» (00012): правка рантайм-ролью, поле в журнале, поиск по ним.
	in.AltTitles = "Test Show\nTS"
	if err := svc.UpdateAnime(ctx, who, id, in); err != nil {
		t.Fatalf("правка других названий под %s: %v", appRole, err)
	}
	var fields string
	if err := app.QueryRow(ctx, `SELECT details->>'fields' FROM admin_audit_log WHERE action = 'anime.update' ORDER BY id DESC LIMIT 1`).Scan(&fields); err != nil || fields != `["alt_titles"]` {
		t.Fatalf("журнал правки: %q %v", fields, err)
	}
	if err := svc.SetAnimePublished(ctx, who, id, true); err != nil {
		t.Fatalf("публикация: %v", err)
	}
	if err := svc.SetAnimePublished(ctx, who, id, true); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повторная публикация: %v", err)
	}
	q := db.New(app)
	if a, err := q.GetPublishedAnimeBySlug(ctx, "test-show"); err != nil || a.Title != "Тест 2" || a.AltTitles != "Test Show\nTS" {
		t.Fatalf("опубликованный тайтл не виден каталогу: %v", err)
	}
	eid, err := svc.CreateEpisode(ctx, who, id, manage.EpisodeInput{Number: "1", Title: "Первый"})
	if err != nil {
		t.Fatalf("эпизод: %v", err)
	}
	if _, err := svc.CreateEpisode(ctx, who, id, manage.EpisodeInput{Number: "1"}); !errors.Is(err, manage.ErrConflict) {
		t.Fatalf("дубль номера: %v", err)
	}
	if _, err := svc.CreateEpisode(ctx, who, 999999, manage.EpisodeInput{Number: "1"}); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("эпизод к несуществующему тайтлу: %v", err)
	}
	if err := svc.UpdateEpisode(ctx, who, eid, manage.EpisodeInput{Number: "2", Title: "Второй"}); err != nil {
		t.Fatalf("правка эпизода: %v", err)
	}
	// ADR 0015: без действующей записи прав эпизод не публикуется.
	if err := svc.SetEpisodePublished(ctx, who, eid, true); !errors.Is(err, manage.ErrNoRights) {
		t.Fatalf("публикация без прав: %v", err)
	}
	if err := svc.SetEpisodePublished(ctx, who, eid, false); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("снятие черновика: %v", err)
	}
	if _, err := svc.CreateRights(ctx, who, id, manage.RightsInput{Episode: "2", Basis: "own", Holder: "Владелец", ContractRef: "исходники/2026",
		Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"}); err != nil {
		t.Fatalf("права на эпизод: %v", err)
	}
	if err := svc.SetEpisodePublished(ctx, who, eid, true); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetEpisodePublished(ctx, who, eid, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteEpisode(ctx, who, eid); err != nil {
		t.Fatalf("удаление эпизода: %v", err)
	}
	if _, err := svc.CreateEpisode(ctx, who, id, manage.EpisodeInput{Number: "3"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetAnimePublished(ctx, who, id, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteAnime(ctx, who, id); err != nil {
		t.Fatalf("удаление тайтла (каскад эпизодов): %v", err)
	}
	if err := svc.DeleteAnime(ctx, who, id); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("повторное удаление: %v", err)
	}
	if err := svc.LogAuth(ctx, who, "auth.login", nil); err != nil {
		t.Fatal(err)
	}

	log, err := svc.Audit(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var acts []string
	for i := len(log) - 1; i >= 0; i-- {
		e := log[i]
		if e.Actor != "owner" || e.Ip != "192.0.2.1" || !e.At.Valid {
			t.Errorf("запись без автора/адреса/времени: %+v", e)
		}
		acts = append(acts, e.Action)
	}
	want := "anime.create anime.update anime.update anime.publish episode.create episode.update rights.create episode.publish episode.unpublish episode.delete episode.create anime.unpublish anime.delete auth.login"
	if got := strings.Join(acts, " "); got != want {
		t.Fatalf("журнал:\n%s\nждали:\n%s", got, want)
	}
	var det map[string]any
	if err := json.Unmarshal([]byte(log[1].Details), &det); err != nil || det["slug"] != "test-show" {
		t.Fatalf("детали удаления: %s %v", log[1].Details, err)
	}
	if page, err := svc.Audit(ctx, log[2].ID); err != nil || len(page) != len(log)-3 {
		t.Fatalf("страница журнала: %d %v", len(page), err)
	}

	// Журнал неизменяем: рантайм-роль — нет прав; владелец (мигратор) — триггер.
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	for _, p := range []*pgxpool.Pool{app, mig} {
		for _, sql := range []string{`UPDATE admin_audit_log SET actor = 'x'`, `DELETE FROM admin_audit_log`, `TRUNCATE admin_audit_log`} {
			if _, err := p.Exec(ctx, sql); err == nil {
				t.Errorf("журнал изменён: %s", sql)
			}
		}
	}
	var n int
	if err := mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log`).Scan(&n); err != nil || n != len(log) {
		t.Fatalf("записей после попыток: %d %v", n, err)
	}
	// Откат: ошибка внутри транзакции не оставляет ни изменения, ни записи.
	if _, err := svc.CreateEpisode(ctx, who, id, manage.EpisodeInput{Number: "1"}); err == nil {
		t.Fatal("эпизод к удалённому тайтлу")
	}
	if err := mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log`).Scan(&n); err != nil || n != len(log) {
		t.Fatalf("запись журнала без изменения: %d", n)
	}
}
