package migtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/feed"
)

// TestSocialFeedAsAppRole — социальная лента (ADR 0097) на настоящей БД под рантайм-ролью goanime_app:
// черновики и запланированные статьи не попадают; скрытые и удалённые комментарии и заблокированные авторы
// исключены; избранное только при открытом профиле и открытом избранном; права content_rights по стране;
// user_mute скрывает записи только для скрывшего; без почты; фрагмент комментария — простой текст.
func TestSocialFeedAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx := m.ctx
	svc := feed.Service{DB: m.app.DB.(*pgxpool.Pool)}
	id := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := m.owner.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := m.owner.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}

	// Тайтл A — права WW; тайтл B — права только JP; тайтл D — черновик.
	aID := id(`INSERT INTO anime (slug, title, kind, year, status, published_at) VALUES ('feed-a', 'Feed A', 'tv', 2020, 'published', now()) RETURNING id`)
	bID := id(`INSERT INTO anime (slug, title, kind, year, status, published_at) VALUES ('feed-b', 'Feed B', 'tv', 2020, 'published', now()) RETURNING id`)
	dID := id(`INSERT INTO anime (slug, title, kind, year, status) VALUES ('feed-d', 'Feed D draft', 'tv', 2020, 'draft') RETURNING id`)
	for _, aid := range []int64{aID, bID} {
		terr := "WW"
		if aid == bID {
			terr = "JP"
		}
		exec(`INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state) VALUES ($1, 'own', 'owner', 'test', $2, 'stream', '2020-01-01', 'approved')`, aid, terr)
	}
	epA := id(`INSERT INTO episodes (anime_id, number, status, published_at) VALUES ($1, 1, 'published', now() - interval '2 hours') RETURNING id`, aID)
	epADraft := id(`INSERT INTO episodes (anime_id, number, status) VALUES ($1, 2, 'draft') RETURNING id`, aID)
	epB := id(`INSERT INTO episodes (anime_id, number, status, published_at) VALUES ($1, 1, 'published', now() - interval '2 hours') RETURNING id`, bID)
	epD := id(`INSERT INTO episodes (anime_id, number, status, published_at) VALUES ($1, 1, 'published', now() - interval '2 hours') RETURNING id`, dID)

	viewer := func(email, nick, code string, profile, favs, disabled bool) int64 {
		v := addViewer(t, m, email, "ru", true)
		exec(`UPDATE viewer_users SET nickname = $2, public_id = $3, profile_public = $4, favorites_public = $5, disabled = $6 WHERE id = $1`, v, nick, code, profile, favs, disabled)
		return v
	}
	pub := viewer("feed-pub@example.com", "FeedPub", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1", true, true, false)
	priv := viewer("feed-priv@example.com", "FeedPriv", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2", false, true, false)
	favClosed := viewer("feed-favclosed@example.com", "FeedFavClosed", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa3", true, false, false)
	dis := viewer("feed-dis@example.com", "FeedDis", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa4", true, true, true)
	watcher := viewer("feed-watcher@example.com", "FeedWatcher", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa5", false, false, false)

	comment := func(ep int64, v int64, body, extra string) {
		switch extra {
		case "":
			exec(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, $2, $3)`, ep, v, body)
		case "hidden":
			exec(`INSERT INTO episode_comments (episode_id, viewer_id, body, hidden_at) VALUES ($1, $2, $3, now())`, ep, v, body)
		case "deleted":
			exec(`INSERT INTO episode_comments (episode_id, viewer_id, body, deleted_at) VALUES ($1, $2, $3, now())`, ep, v, body)
		default:
			t.Fatalf("extra %q", extra)
		}
	}
	comment(epA, pub, `<script>alert("feed")</script> открытый комментарий`, "")
	comment(epA, pub, "скрытый модерацией комментарий", "hidden")
	comment(epA, pub, "удалённый автором комментарий", "deleted")
	comment(epA, dis, "комментарий заблокированного", "")
	comment(epA, priv, "комментарий закрытого профиля", "")
	comment(epADraft, pub, "комментарий черновика серии", "")
	comment(epB, pub, "комментарий серии только для JP", "")
	comment(epD, pub, "комментарий черновика тайтла", "")
	exec(`INSERT INTO episode_comments (episode_id, viewer_id, body) VALUES ($1, NULL, 'комментарий удалённого аккаунта')`, epA)

	art := id(`INSERT INTO articles (slug, title, body, status, published_at) VALUES ('feed-article', 'Feed article', repeat('text ', 10), 'published', now() - interval '1 hour') RETURNING id`)
	id(`INSERT INTO articles (slug, title, body, status) VALUES ('feed-article-draft', 'Feed draft article', repeat('text ', 10), 'draft') RETURNING id`)
	id(`INSERT INTO articles (slug, title, body, status, published_at) VALUES ('feed-article-later', 'Feed scheduled article', repeat('text ', 10), 'published', now() + interval '2 days') RETURNING id`)
	exec(`INSERT INTO article_comments (article_id, viewer_id, body) VALUES ($1, $2, 'комментарий к статье')`, art, priv)
	exec(`INSERT INTO article_comments (article_id, viewer_id, body, hidden_at) VALUES ($1, $2, 'скрытый комментарий к статье', now())`, art, pub)

	for _, v := range []int64{pub, priv, favClosed, dis} {
		exec(`INSERT INTO viewer_favorites (viewer_id, anime_id) VALUES ($1, $2)`, v, aID)
	}
	exec(`INSERT INTO viewer_favorites (viewer_id, anime_id) VALUES ($1, $2), ($1, $3)`, pub, bID, dID)

	all := feed.Sources{Episodes: true, EpisodeComments: true, ArticleComments: true, Favorites: true, Articles: true, Profiles: true}
	dump := func(items []feed.Item) string {
		var sb strings.Builder
		for _, it := range items {
			fmt.Fprintf(&sb, "%s|%s|%d|%s|%s|%s|%s|%s\n", it.Kind, it.AnimeSlug, it.EpisodeNumber, it.ArticleSlug, it.Nickname, it.PublicID, it.Snippet, it.AvatarKey)
		}
		return sb.String()
	}
	list := func(src feed.Sources) string {
		t.Helper()
		items, _, err := svc.List(context.Background(), src, 1, 100)
		if err != nil {
			t.Fatal(err)
		}
		return dump(items)
	}
	has := func(s, sub string) bool { return strings.Contains(s, sub) }

	ww := all
	ww.Country = "RU"
	got := list(ww)
	for _, want := range []string{
		"episode|feed-a|1|",
		`<script>alert("feed")</script> открытый комментарий`,
		"комментарий закрытого профиля",
		"article_comment||0|feed-article|FeedPriv|",
		"article||0|feed-article|",
		"favorite|feed-a|0||FeedPub|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1",
	} {
		if !has(got, want) {
			t.Errorf("нет %q в ленте:\n%s", want, got)
		}
	}
	for _, bad := range []string{
		"episode|feed-a|2|", "episode|feed-d|", "episode|feed-b|",
		"скрытый модерацией", "удалённый автором", "комментарий заблокированного", "черновика серии", "только для JP", "черновика тайтла", "удалённого аккаунта",
		"скрытый комментарий к статье", "draft article", "scheduled article", "feed-article-draft", "feed-article-later",
		"FeedPriv|aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2", "FeedFavClosed", "FeedDis", "favorite|feed-b|", "favorite|feed-d|",
		"@example.com",
	} {
		if has(got, bad) {
			t.Errorf("в ленте лишнее %q:\n%s", bad, got)
		}
	}
	// Комментарий закрытого профиля виден, но без ссылки на профиль.
	if !has(got, "|FeedPriv||комментарий закрытого профиля") {
		t.Errorf("закрытый профиль не должен давать код:\n%s", got)
	}

	// Япония: серия B и её комментарий и избранное B появляются.
	jp := all
	jp.Country = "JP"
	gotJP := list(jp)
	for _, want := range []string{"episode|feed-b|1|", "только для JP", "favorite|feed-b|"} {
		if !has(gotJP, want) {
			t.Errorf("JP: нет %q:\n%s", want, gotJP)
		}
	}

	// user_mute: watcher скрыл pub — его комментарии и избранное пропадают только для watcher.
	exec(`INSERT INTO viewer_mutes (user_id, muted_user_id) VALUES ($1, $2)`, watcher, pub)
	muted := ww
	muted.ViewerID = watcher
	gotMuted := list(muted)
	if has(gotMuted, "открытый комментарий") || has(gotMuted, "favorite|feed-a|0||FeedPub") {
		t.Errorf("mute: записи скрытого зрителя видны скрывшему:\n%s", gotMuted)
	}
	if !has(gotMuted, "комментарий закрытого профиля") {
		t.Errorf("mute: пропали чужие записи:\n%s", gotMuted)
	}
	other := ww
	other.ViewerID = priv
	if g := list(other); !has(g, "открытый комментарий") || !has(g, "favorite|feed-a|0||FeedPub") {
		t.Errorf("mute другого зрителя повлиял:\n%s", g)
	}

	// public_profiles выключен: кодов профилей нет.
	noProf := ww
	noProf.Profiles = false
	if g := list(noProf); has(g, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1") {
		t.Errorf("код профиля при выключенном public_profiles:\n%s", g)
	}

	// Выключенные источники не читаются; фильтр одного вида.
	only := feed.Sources{Articles: true}
	g := list(only)
	if !has(g, "article||0|feed-article|") || strings.Count(g, "\n") != 1 {
		t.Errorf("только статьи: %s", g)
	}

	// Постраничный вывод: серии A (1) — одна запись на страницу.
	eps := feed.Sources{Episodes: true, Country: "JP"}
	p1, more1, err := svc.List(ctx, eps, 1, 1)
	if err != nil || len(p1) != 1 || !more1 {
		t.Fatalf("страница 1: %d %v %v", len(p1), more1, err)
	}
	p2, more2, err := svc.List(ctx, eps, 2, 1)
	if err != nil || len(p2) != 1 || more2 || p2[0].AnimeSlug == p1[0].AnimeSlug {
		t.Fatalf("страница 2: %+v %v %v", p2, more2, err)
	}

	// Фрагмент: простой текст, обрезка.
	if s := feed.Snippet("  a\n\n b  " + strings.Repeat("я", 300)); !strings.HasPrefix(s, "a b ") || len([]rune(s)) != feed.SnippetRunes+1 {
		t.Errorf("Snippet: %q", s)
	}
}
