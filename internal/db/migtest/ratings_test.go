package migtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/auth"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/flags"
	"goanime/internal/home"
	"goanime/internal/ratelimit"
	"goanime/internal/rating"
	"goanime/internal/server"
	"goanime/internal/viewer"
)

// TestRatingsRealStack — оценки тайтлов (ADR 0031) на настоящем стеке под goanime_app: флаг выключен —
// маршрута нет; гость видит среднюю без формы; зритель меняет только свою оценку (CSRF, владелец
// из сессии, чужой user_id в форме игнорируется); неподтверждённый — 403; недоступный в стране
// зрителя или снятый с публикации тайтл — 404; порог показа средней и «Топ по оценкам»; оценки
// отключённых зрителей не считаются; параллельные оценки дают одну строку; колоночный грант.
func TestRatingsRealStack(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	pool := func(role string) *pgxpool.Pool {
		x := u
		if role != "" {
			x = asRole(t, u, role)
		}
		p, err := pgxpool.New(ctx, x)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	owner, mig, app := pool(""), pool(migratorRole), pool(appRole)
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := auth.NewBox(key)
	if err != nil {
		t.Fatal(err)
	}
	mailer := &capture{}
	vs := viewer.Service{DB: app, Mail: mailer, BaseURL: "http://example.com", SyncMail: true}
	q := db.New(app)
	authSvc := auth.Service{Q: q, Box: box}
	on := flags.File{CurrentLevel: "L3", Flags: map[string]flags.Flag{"ratings": {Level: "L3", Default: true}}}
	mk := func(f flags.File, ratings bool) http.Handler {
		return server.New(server.Deps{DB: app, Flags: f, Home: home.Service{Q: q, Ratings: ratings},
			Catalog: catalog.Service{Q: q, Ratings: ratings}, Pages: catalog.Service{Q: q, Ratings: ratings},
			Admin: authSvc, Viewers: vs, AdminViewers: vs, BaseURL: "http://example.com",
			RatingLimiter: ratelimit.New(1000, 1000, 100, nil)}) // лимит проверяет TestRatingsHTTP
	}
	h, hOff := mk(on, true), mk(flags.File{CurrentLevel: "L1"}, false)

	var aid, draftID int64
	var slug, draftSlug, title string
	if err := owner.QueryRow(ctx, `SELECT id, slug, title FROM anime WHERE status = 'published' ORDER BY id LIMIT 1`).Scan(&aid, &slug, &title); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `SELECT id, slug FROM anime WHERE status = 'draft' ORDER BY id LIMIT 1`).Scan(&draftID, &draftSlug); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{aid, draftID} {
		if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, valid_from, state)
			VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', '2020-01-01', 'approved')`, id); err != nil {
			t.Fatal(err)
		}
	}
	page, action := "/anime/"+slug, server.RatingsPrefix+slug

	// Три зрителя по приглашениям, у каждого свой «браузер».
	ids := map[string]int64{}
	users := map[string]*browser{}
	for _, email := range []string{"ra@example.com", "rb@example.com", "rc@example.com"} {
		if _, err := vs.CreateInvite(ctx, viewer.Actor{Name: "owner"}, email); err != nil {
			t.Fatal(err)
		}
		if _, err := vs.Register(ctx, mailer.last(t, "invite"), "password of "+email, "192.0.2.1"); err != nil {
			t.Fatal(err)
		}
		var id int64
		if err := owner.QueryRow(ctx, `SELECT id FROM viewer_users WHERE email = $1`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[email] = id
		b := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
		tok := b.csrf("/account/login")
		if r := b.do(http.MethodPost, "/account/login", url.Values{"_csrf": {tok}, "email": {email}, "password": {"password of " + email}}); r.Code != http.StatusSeeOther {
			t.Fatalf("вход %s: %d", email, r.Code)
		}
		users[email] = b
	}
	a, b, c := users["ra@example.com"], users["rb@example.com"], users["rc@example.com"]
	score := func(email string) int {
		t.Helper()
		var s int
		err := owner.QueryRow(ctx, `SELECT COALESCE((SELECT score FROM anime_ratings WHERE user_id = $1 AND anime_id = $2), 0)`, ids[email], aid).Scan(&s)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	rate := func(br *browser, path, v string, extra url.Values) *http.Response {
		t.Helper()
		form := url.Values{"_csrf": {br.csrf(page)}, "score": {v}}
		for k, vv := range extra {
			form[k] = vv
		}
		return br.do(http.MethodPost, path, form).Result()
	}

	// 0. Флаг выключен: маршрута нет, блока и звёзд на странице нет.
	off := &browser{t: t, h: hOff, cookies: a.cookies}
	if r := off.do(http.MethodPost, action, url.Values{"_csrf": {a.csrf("/account")}, "score": {"7"}}); r.Code != http.StatusNotFound {
		t.Fatalf("флаг выключен: POST %d", r.Code)
	}
	if body := off.do(http.MethodGet, page, nil).Body.String(); strings.Contains(body, `id="rating"`) || strings.Contains(body, "★") || strings.Contains(body, server.RatingsPrefix) {
		t.Fatal("флаг выключен: блок оценки на странице")
	}

	// 1. Гость: средняя («Нет оценок») и приглашение войти, формы нет; POST без CSRF — 403.
	guest := &browser{t: t, h: h, cookies: map[string]*http.Cookie{}}
	gr := guest.do(http.MethodGet, page, nil)
	gb := gr.Body.String()
	if !strings.Contains(gb, `id="rating"`) || !strings.Contains(gb, "Нет оценок") || !strings.Contains(gb, "Войдите") || strings.Contains(gb, `name="score"`) {
		t.Fatalf("гость:\n%s", gb)
	}
	if len(gr.Result().Cookies()) != 0 {
		t.Fatal("гость получил cookie на странице тайтла")
	}
	if r := guest.do(http.MethodPost, action, url.Values{"score": {"7"}}); r.Code != http.StatusForbidden {
		t.Fatalf("гость без CSRF: %d", r.Code)
	}

	// 2. Зритель: форма, страница не кэшируется общими кэшами; без CSRF — 403.
	ar := a.do(http.MethodGet, page, nil)
	if body := ar.Body.String(); !strings.Contains(body, `name="score" value="5"`) || !strings.Contains(body, `action="`+action+`"`) {
		t.Fatalf("нет формы оценки:\n%s", body)
	}
	if ar.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("кэш страницы зрителя: %q", ar.Header().Get("Cache-Control"))
	}
	if r := a.do(http.MethodPost, action, url.Values{"score": {"7"}}); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}

	// 3. Оценка A с чужим user_id в форме: пишется только A.
	if r := rate(a, action, "4", url.Values{"user_id": {fmt.Sprint(ids["rb@example.com"])}, "anime_id": {fmt.Sprint(draftID)}}); r.StatusCode != http.StatusSeeOther || r.Header.Get("Location") != page+"#rating" {
		t.Fatalf("оценка A: %d %s", r.StatusCode, r.Header.Get("Location"))
	}
	if score("ra@example.com") != 4 || score("rb@example.com") != 0 {
		t.Fatalf("оценка A записана не туда: A=%d B=%d", score("ra@example.com"), score("rb@example.com"))
	}
	if body := a.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, "Ваша оценка: <strong>4</strong>") || !strings.Contains(body, "Оценок пока мало") || !strings.Contains(body, "Снять оценку") {
		t.Fatalf("A после оценки:\n%s", body)
	}
	// Вне шкалы и не число — 400; неверный slug, черновик и несуществующий тайтл — 404.
	for _, v := range []string{"6", "10", "11", "-1", "04", "abc", "", "1.5"} {
		if r := rate(a, action, v, nil); r.StatusCode != http.StatusBadRequest {
			t.Errorf("score=%q: %d", v, r.StatusCode)
		}
	}
	for _, p := range []string{server.RatingsPrefix + draftSlug, server.RatingsPrefix + "no-such-title", server.RatingsPrefix + "BAD_slug"} {
		if r := rate(a, p, "5", nil); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.StatusCode)
		}
	}
	if score("ra@example.com") != 4 {
		t.Fatal("ошибочные запросы изменили оценку")
	}

	// 4. Порог показа: при трёх оценках — средняя и число; на карточке каталога — «★ 3.0 (3)».
	rate(b, action, "2", nil)
	rate(c, action, "3", nil)
	if body := guest.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, "<strong>3.0</strong>") || !strings.Contains(body, "3 оценки") {
		t.Fatalf("средняя после трёх оценок:\n%s", body)
	}
	if body := guest.do(http.MethodGet, "/search?"+url.Values{"q": {title}}.Encode(), nil).Body.String(); !strings.Contains(body, "3.0 (3)") || !strings.Contains(body, "Оценка 3.0 из 5, 3 оценки") {
		t.Fatalf("нет оценки на карточке каталога")
	}
	// Изменение: та же строка, новая средняя.
	rate(a, action, "5", nil)
	var rows int
	_ = owner.QueryRow(ctx, `SELECT count(*) FROM anime_ratings WHERE user_id = $1`, ids["ra@example.com"]).Scan(&rows)
	if rows != 1 || score("ra@example.com") != 5 {
		t.Fatalf("изменение оценки: строк=%d оценка=%d", rows, score("ra@example.com"))
	}
	if body := guest.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, "<strong>3.3</strong>") {
		t.Fatal("средняя не пересчиталась после изменения")
	}

	// 5. «Снять оценку» B: только своя строка; повтор — тот же 303.
	for range 2 {
		if r := rate(b, action, "0", url.Values{"user_id": {fmt.Sprint(ids["ra@example.com"])}}); r.StatusCode != http.StatusSeeOther {
			t.Fatalf("снять B: %d", r.StatusCode)
		}
	}
	if score("rb@example.com") != 0 || score("ra@example.com") != 5 || score("rc@example.com") != 3 {
		t.Fatal("снятие B задело чужие оценки")
	}
	rate(b, action, "2", nil)

	// 6. Неподтверждённый адрес: форма не показывается, запись — 403.
	if _, err := owner.Exec(ctx, `UPDATE viewer_users SET email_confirmed_at = NULL WHERE id = $1`, ids["rb@example.com"]); err != nil {
		t.Fatal(err)
	}
	if body := b.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, "Подтвердите адрес почты") || strings.Contains(body, `name="score"`) {
		t.Fatal("неподтверждённый видит форму")
	}
	if r := b.do(http.MethodPost, action, url.Values{"_csrf": {b.csrf("/account")}, "score": {"1"}}); r.Code != http.StatusForbidden {
		t.Fatalf("неподтверждённый: %d", r.Code)
	}
	if score("rb@example.com") != 2 {
		t.Fatal("неподтверждённый изменил оценку")
	}
	if _, err := owner.Exec(ctx, `UPDATE viewer_users SET email_confirmed_at = now() WHERE id = $1`, ids["rb@example.com"]); err != nil {
		t.Fatal(err)
	}

	// 7. Права только на JP, страна неизвестна: оценить нельзя (404), форма не показывается,
	// но свою оценку можно снять.
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET territories = 'JP' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if r := rate(c, action, "2", nil); r.StatusCode != http.StatusNotFound {
		t.Fatalf("вне территории: %d", r.StatusCode)
	}
	if body := c.do(http.MethodGet, page, nil).Body.String(); !strings.Contains(body, "когда он доступен для просмотра") || strings.Contains(body, `name="score" value="1"`) || !strings.Contains(body, "Снять оценку") {
		t.Fatalf("вне территории:\n%s", body)
	}
	if n, err := q.UpsertAnimeRating(ctx, db.UpsertAnimeRatingParams{UserID: ids["rc@example.com"], Score: 1, Slug: slug, Country: "JP"}); err != nil || n != 1 {
		t.Fatalf("JP: %d %v", n, err)
	}
	if score("rc@example.com") != 1 {
		t.Fatal("оценка из JP не записалась")
	}
	if _, err := owner.Exec(ctx, `UPDATE content_rights SET territories = 'WW' WHERE anime_id = $1`, aid); err != nil {
		t.Fatal(err)
	}

	// 8. Параллельные оценки одного зрителя — одна строка (PRIMARY KEY + UPSERT).
	tokA := a.cookies["hp_viewer"] // SecureCookies=false: cookie без префикса __Host-
	if tokA == nil {
		t.Fatal("нет cookie сессии A")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- vs.RateAnime(ctx, tokA.Value, slug, i%rating.Max+1, "")
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("параллельная оценка: %v", err)
		}
	}
	_ = owner.QueryRow(ctx, `SELECT count(*) FROM anime_ratings WHERE user_id = $1 AND anime_id = $2`, ids["ra@example.com"], aid).Scan(&rows)
	if rows != 1 {
		t.Fatalf("гонка: %d строк", rows)
	}

	// 9. Права роли: колонки владельца не меняются, шкала проверяется в БД.
	if _, err := app.Exec(ctx, `UPDATE anime_ratings SET user_id = $1 WHERE user_id = $2`, ids["rb@example.com"], ids["ra@example.com"]); err == nil {
		t.Fatal("приложение переписало user_id")
	}
	if _, err := app.Exec(ctx, `UPDATE anime_ratings SET anime_id = $1`, draftID); err == nil {
		t.Fatal("приложение переписало anime_id")
	}
	if _, err := app.Exec(ctx, `UPDATE anime_ratings SET score = 6 WHERE user_id = $1`, ids["ra@example.com"]); err == nil {
		t.Fatal("оценка вне шкалы принята")
	}
	if _, err := app.Exec(ctx, `TRUNCATE anime_ratings`); err == nil {
		t.Fatal("приложение очистило таблицу")
	}

	// 10. Отключённый зритель не учитывается; «Топ по оценкам» — от 10 оценок.
	setVotes := func(n int) {
		t.Helper()
		if _, err := owner.Exec(ctx, `DELETE FROM anime_ratings WHERE anime_id = $1 AND user_id NOT IN ($2, $3, $4)`, aid, ids["ra@example.com"], ids["rb@example.com"], ids["rc@example.com"]); err != nil {
			t.Fatal(err)
		}
		hash := "$argon2id$v=19$m=65536,t=1,p=1$c2FsdHNhbHRzYWx0$aGFzaGhhc2hoYXNoaGFzaGhhc2hoYXNoaGFzaGhhc2g"
		for i := range n {
			var id int64
			if err := owner.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ($1, $2, now())
				ON CONFLICT (email) DO UPDATE SET disabled = false RETURNING id`, fmt.Sprintf("top%d@example.com", i), hash).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if _, err := owner.Exec(ctx, `INSERT INTO anime_ratings (user_id, anime_id, score) VALUES ($1, $2, 5)`, id, aid); err != nil {
				t.Fatal(err)
			}
		}
	}
	setVotes(rating.MinTop - 4) // + 3 своих = MinTop - 1
	if body := guest.do(http.MethodGet, "/", nil).Body.String(); strings.Contains(body, "Топ по оценкам") || !strings.Contains(body, "Новые в каталоге") {
		t.Fatal("топ при числе оценок меньше порога или нет «Новых в каталоге»")
	}
	setVotes(rating.MinTop - 3)
	home := guest.do(http.MethodGet, "/", nil).Body.String()
	if !strings.Contains(home, "Топ по оценкам") || !strings.Contains(home, `href="`+page+`"`) || !strings.Contains(home, fmt.Sprintf("(%d)", rating.MinTop)) {
		t.Fatalf("нет топа при %d оценках", rating.MinTop)
	}
	if strings.Contains(home, "Новые в каталоге") {
		t.Fatal("«Топ по оценкам» не заменил «Новые в каталоге»")
	}
	if _, err := owner.Exec(ctx, `UPDATE viewer_users SET disabled = true WHERE email = 'top0@example.com'`); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(guest.do(http.MethodGet, "/", nil).Body.String(), "Топ по оценкам") {
		t.Fatal("оценка отключённого зрителя учтена")
	}
	// Снятый с публикации тайтл пропадает из топа и не оценивается.
	setVotes(rating.MinTop)
	if _, err := owner.Exec(ctx, `UPDATE anime SET status = 'draft', published_at = NULL WHERE id = $1`, aid); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(guest.do(http.MethodGet, "/", nil).Body.String(), "Топ по оценкам") {
		t.Fatal("черновик в топе")
	}
	if r := a.do(http.MethodPost, action, url.Values{"_csrf": {a.csrf("/account")}, "score": {"5"}}); r.Code != http.StatusNotFound {
		t.Fatalf("черновик: %d", r.Code)
	}
	if r := guest.do(http.MethodGet, page, nil); r.Code != http.StatusNotFound {
		t.Fatalf("страница черновика: %d", r.Code)
	}
}
