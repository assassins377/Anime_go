package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"goanime/internal/feed"
	"goanime/internal/flags"
)

// fakeFeed — лента в памяти для HTTP-тестов (ADR 0097).
type fakeFeed struct {
	mu    sync.Mutex
	items []feed.Item
	last  feed.Sources
	pages []int
}

func (f *fakeFeed) List(_ context.Context, src feed.Sources, page, perPage int) ([]feed.Item, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.last = src
	f.pages = append(f.pages, page)
	var all []feed.Item
	for _, it := range f.items {
		switch it.Kind {
		case feed.KindEpisode:
			if !src.Episodes {
				continue
			}
		case feed.KindEpisodeComment:
			if !src.EpisodeComments {
				continue
			}
		case feed.KindArticleComment:
			if !src.ArticleComments {
				continue
			}
		case feed.KindFavorite:
			if !src.Favorites {
				continue
			}
		case feed.KindArticle:
			if !src.Articles {
				continue
			}
		}
		all = append(all, it)
	}
	start := (page - 1) * perPage
	if start >= len(all) {
		return nil, false, nil
	}
	end := start + perPage
	more := end < len(all)
	if end > len(all) {
		end = len(all)
	}
	return all[start:end], more, nil
}

func feedFlags(on bool, extra map[string]bool) flags.File {
	f := flags.File{CurrentLevel: "L5", Flags: map[string]flags.Flag{
		"auth_ui":              {Level: "L3", Default: true},
		"articles":             {Level: "L4", Default: true},
		"episode_comments":     {Level: "L4", Default: true},
		"public_profiles":      {Level: "L3", Default: true},
		"favorites":            {Level: "L3", Default: true},
		"user_mute":            {Level: "L4", Default: true},
		"social_feed":          {Level: "L5", Default: on},
		"in_app_notifications": {Level: "L4", Default: true},
	}}
	for k, v := range extra {
		fl := f.Flags[k]
		fl.Default = v
		f.Flags[k] = fl
	}
	return f
}

func feedClient(t *testing.T, on bool, extra map[string]bool) (*adminClient, *fakeViewers, *fakeFeed) {
	t.Helper()
	ff := &fakeFeed{}
	c, fv := viewerClient(t, func(d *Deps) {
		d.Feed = ff
		d.Mutes = newMemMutes()
		d.Comments = &fakeEpisodeComments{}
		d.Articles = newFakeArticles()
		d.Favorites = &fakeFavorites{}
		d.Flags = feedFlags(on, extra)
	})
	return c, fv, ff
}

func TestSocialFeedFlagOff(t *testing.T) {
	c, _, _ := feedClient(t, false, nil)
	if r := c.get("/"); r.Code != http.StatusOK || strings.Contains(r.Body.String(), `href="/feed"`) {
		t.Fatalf("ссылка «Лента» не должна быть при выключенном флаге: %d", r.Code)
	}
	if r := c.get("/feed"); r.Code != http.StatusNotFound {
		t.Fatalf("GET /feed при выключенном флаге: %d, ждали 404", r.Code)
	}
}

func TestSocialFeedPageFiltersAndPagination(t *testing.T) {
	c, _, ff := feedClient(t, true, nil)
	ff.items = []feed.Item{
		{Kind: feed.KindEpisode, AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 2},
		{Kind: feed.KindEpisodeComment, AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 1, CommentID: 5, Snippet: "привет", Nickname: "Боб", PublicID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
		{Kind: feed.KindArticleComment, ArticleSlug: "news", ArticleTitle: "Новости", CommentID: 6, Snippet: "<script>alert(1)</script>", Nickname: ""},
		{Kind: feed.KindFavorite, AnimeSlug: "lantern", AnimeTitle: "Фонарь", Nickname: "Кэрол"},
		{Kind: feed.KindArticle, ArticleSlug: "news", ArticleTitle: "Новости"},
	}
	if r := c.get("/"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), `href="/feed"`) {
		t.Fatalf("нет ссылки «Лента» при включённом флаге: %d", r.Code)
	}
	r := c.get("/feed")
	if r.Code != http.StatusOK {
		t.Fatalf("GET /feed: %d", r.Code)
	}
	if cc := r.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
		t.Fatalf("Cache-Control: %q", cc)
	}
	body := r.Body.String()
	for _, want := range []string{
		`href="/feed?kind=episodes"`, `href="/feed?kind=comments"`, `href="/feed?kind=favorites"`, `href="/feed?kind=articles"`,
		`href="/anime/lantern/episodes/2"`, `href="/anime/lantern/episodes/1#c5"`, `href="/articles/news#c6"`, `href="/anime/lantern"`,
		`href="/u/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"`,
		"&lt;script&gt;alert(1)&lt;/script&gt;",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("нет %s", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("фрагмент комментария не экранирован")
	}
	if !ff.last.Episodes || !ff.last.EpisodeComments || !ff.last.ArticleComments || !ff.last.Favorites || !ff.last.Articles || !ff.last.Profiles {
		t.Fatalf("источники all: %+v", ff.last)
	}

	// Фильтр comments: только комментарии.
	if r := c.get("/feed?kind=comments"); r.Code != http.StatusOK {
		t.Fatalf("kind=comments: %d", r.Code)
	}
	if l := ff.last; l.Episodes || !l.EpisodeComments || !l.ArticleComments || l.Favorites || l.Articles {
		t.Fatalf("источники comments: %+v", l)
	}
	if r := c.get("/feed?kind=favorites"); r.Code != http.StatusOK || ff.last.Favorites == false || ff.last.Episodes {
		t.Fatalf("kind=favorites: %d %+v", r.Code, ff.last)
	}

	// Неверные kind и page → 400.
	for _, q := range []string{"kind=users", "kind=ALL", "kind=%3Cscript%3E", "page=0", "page=abc", "page=1001", "page=-1", "page=01", "kind=episodes&page=x"} {
		if r := c.get("/feed?" + q); r.Code != http.StatusBadRequest {
			t.Errorf("/feed?%s: %d, ждали 400", q, r.Code)
		}
	}

	// Пагинация: 25 записей → 2 страницы.
	ff.items = nil
	for i := 0; i < 25; i++ {
		ff.items = append(ff.items, feed.Item{Kind: feed.KindEpisode, AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: i + 1})
	}
	r = c.get("/feed?kind=episodes")
	if b := r.Body.String(); !strings.Contains(b, `href="/feed?kind=episodes&amp;page=2"`) || strings.Contains(b, "feed.page_prev") {
		t.Fatalf("страница 1: нет ссылки на страницу 2")
	}
	r = c.get("/feed?kind=episodes&page=2")
	b := r.Body.String()
	if r.Code != http.StatusOK || !strings.Contains(b, `href="/anime/lantern/episodes/25"`) || strings.Contains(b, `page=3`) {
		t.Fatalf("страница 2: %d", r.Code)
	}
	if !strings.Contains(b, `rel="prev"`) {
		t.Fatal("страница 2: нет ссылки назад")
	}
	if r := c.get("/feed?page=3"); r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Здесь пока пусто.") {
		t.Fatalf("пустая страница: %d", r.Code)
	}
}

func TestSocialFeedSourceFlagsAndMuteViewer(t *testing.T) {
	c, fv, ff := feedClient(t, true, map[string]bool{"articles": false, "favorites": false})
	ff.items = []feed.Item{
		{Kind: feed.KindArticle, ArticleSlug: "news", ArticleTitle: "Новости"},
		{Kind: feed.KindArticleComment, ArticleSlug: "news", ArticleTitle: "Новости", Snippet: "x"},
		{Kind: feed.KindFavorite, AnimeSlug: "lantern", AnimeTitle: "Фонарь", Nickname: "Кэрол"},
		{Kind: feed.KindEpisodeComment, AnimeSlug: "lantern", AnimeTitle: "Фонарь", EpisodeNumber: 1, Snippet: "y"},
	}
	r := c.get("/feed?kind=articles")
	if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), "Здесь пока пусто.") || ff.last.Articles || ff.last.ArticleComments {
		t.Fatalf("выключенные статьи: %d %+v", r.Code, ff.last)
	}
	body := c.get("/feed").Body.String()
	if strings.Contains(body, "kind=articles") || strings.Contains(body, "kind=favorites") || strings.Contains(body, "Новости") {
		t.Fatal("вкладки или записи выключенных источников видны")
	}
	if ff.last.ViewerID != 0 {
		t.Fatalf("гость: ViewerID=%d", ff.last.ViewerID)
	}
	fv.add("feed@example.com", "correct horse battery")
	c.viewerLogin("feed@example.com", "correct horse battery", "")
	c.get("/feed")
	if ff.last.ViewerID != fv.ids["feed@example.com"] || ff.last.ViewerID == 0 {
		t.Fatalf("вошедший: ViewerID=%d", ff.last.ViewerID)
	}
}
