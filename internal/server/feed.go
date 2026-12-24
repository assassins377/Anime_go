package server

// Социальная лента активности (L5, ADR 0097, флаг social_feed): GET /feed — новые серии, видимые комментарии,
// открытое избранное зрителей с открытым профилем и опубликованные статьи. Без личных сообщений.
// Фильтры — обычные ссылки ?kind=…, страницы ?page=…; JavaScript не нужен.

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/catalog"
	"goanime/internal/feed"
	"goanime/internal/i18n"
	"goanime/web/templates"
	"goanime/web/view"
)

// ActivityFeed — чтение ленты (реализует feed.Service).
type ActivityFeed interface {
	List(ctx context.Context, src feed.Sources, page, perPage int) ([]feed.Item, bool, error)
}

const (
	feedPageSize = 20
	feedMaxPage  = 1000
)

// FeedKinds — допустимые значения ?kind= (порядок вкладок).
var FeedKinds = []string{"all", "episodes", "comments", "favorites", "articles"}

func socialFeedOn(vf view.Flags, d Deps) bool {
	return vf.SocialFeed && d.Feed != nil
}

func registerSocialFeed(e *echo.Echo, vf view.Flags, d Deps) {
	if !socialFeedOn(vf, d) {
		return
	}
	e.GET("/feed", func(c *echo.Context) error {
		// Лента зависит от скрытых зрителем пользователей (user_mute) и от страны: не кэшируется.
		h := c.Response().Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Robots-Tag", "noindex, nofollow")

		kind := "all"
		if raw := c.QueryParam("kind"); raw != "" {
			ok := false
			for _, k := range FeedKinds {
				if k == raw {
					ok = true
				}
			}
			if !ok {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			kind = raw
		}
		page := 1
		if raw := c.QueryParam("page"); raw != "" {
			n, valid := catalog.ParseIntStrict(raw, 1, feedMaxPage)
			if !valid {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			page = n
		}

		src := feed.Sources{
			Profiles: vf.PublicProfiles,
			Country:  viewerCountry(c.Request(), d),
		}
		if vf.UserMute && d.Mutes != nil {
			if s, ok := viewerSession(c, d); ok {
				src.ViewerID = s.UserID
			}
		}
		want := func(k string) bool { return kind == "all" || kind == k }
		src.Episodes = want("episodes")
		src.EpisodeComments = want("comments") && vf.EpisodeComments && d.Comments != nil
		src.ArticleComments = want("comments") && vf.Articles && d.Articles != nil
		src.Favorites = want("favorites") && vf.Favorites && vf.PublicProfiles && d.Favorites != nil
		src.Articles = want("articles") && vf.Articles && d.Articles != nil

		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		items, more, err := d.Feed.List(ctx, src, page, feedPageSize)
		if err != nil {
			return err
		}
		m := view.Feed{Kind: kind, Page: page, HasPrev: page > 1, HasNext: more && page < feedMaxPage}
		for _, k := range FeedKinds {
			switch k {
			case "comments":
				if !(vf.EpisodeComments && d.Comments != nil) && !(vf.Articles && d.Articles != nil) {
					continue
				}
			case "favorites":
				if !(vf.Favorites && vf.PublicProfiles && d.Favorites != nil) {
					continue
				}
			case "articles":
				if !(vf.Articles && d.Articles != nil) {
					continue
				}
			}
			href := "/feed"
			if k != "all" {
				href += "?kind=" + k
			}
			m.Tabs = append(m.Tabs, view.FeedTab{Kind: k, Label: lt(c, "feed.kind_"+k), Href: href, Active: k == kind})
		}
		for _, it := range items {
			m.Items = append(m.Items, feedItemView(c, it))
		}
		base := "/feed"
		if kind != "all" {
			base += "?kind=" + kind
		}
		sep := "?"
		if kind != "all" {
			sep = "&"
		}
		if m.HasPrev {
			m.PrevURL = base
			if page > 2 {
				m.PrevURL = base + sep + "page=" + strconv.Itoa(page-1)
			}
		}
		if m.HasNext {
			m.NextURL = base + sep + "page=" + strconv.Itoa(page+1)
		}
		pg := view.Page{Title: lt(c, "page.feed"), Flags: vf, Section: "feed"}
		if s, ok := viewerSession(c, d); ok {
			pg.Viewer = adminDisplayName(s)
		}
		return render(c, http.StatusOK, templates.FeedPage(pg, m))
	})
}

func feedItemView(c *echo.Context, it feed.Item) view.FeedItem {
	ctx := c.Request().Context()
	v := view.FeedItem{
		Kind:      it.Kind,
		KindLabel: lt(c, "feed.label_"+it.Kind),
		Snippet:   it.Snippet,
		Actor:     it.Nickname,
	}
	if !it.At.IsZero() {
		v.When = it.At.UTC().Format("02.01.2006 15:04")
		v.WhenISO = it.At.UTC().Format(time.RFC3339)
	}
	animeTitle := i18n.PickContent(ctx, it.AnimeTitle, it.AnimeTitleEn)
	switch it.Kind {
	case feed.KindEpisode, feed.KindEpisodeComment:
		v.Target = animeTitle
		v.TargetURL = fmt.Sprintf("/anime/%s/episodes/%d", it.AnimeSlug, it.EpisodeNumber)
		v.EpisodeNumber = it.EpisodeNumber
		if it.Kind == feed.KindEpisodeComment && it.CommentID > 0 {
			v.TargetURL += fmt.Sprintf("#c%d", it.CommentID)
		}
	case feed.KindFavorite:
		v.Target = animeTitle
		v.TargetURL = "/anime/" + it.AnimeSlug
	case feed.KindArticle, feed.KindArticleComment:
		v.Target = i18n.PickContent(ctx, it.ArticleTitle, it.ArticleTitleEn)
		v.TargetURL = "/articles/" + it.ArticleSlug
		if it.Kind == feed.KindArticleComment && it.CommentID > 0 {
			v.TargetURL += fmt.Sprintf("#c%d", it.CommentID)
		}
	}
	if it.PublicID != "" {
		v.ActorURL = "/u/" + it.PublicID
		v.ActorAvatar = avatarURL(it.AvatarKey)
	}
	if v.Actor == "" && (it.Kind == feed.KindEpisodeComment || it.Kind == feed.KindArticleComment || it.Kind == feed.KindFavorite) {
		v.Actor = lt(c, "profile.default_name")
	}
	if v.Actor != "" {
		v.ActorInitial = profileInitial(v.Actor)
		if v.ActorInitial == "" {
			v.ActorInitial = profileInitial(lt(c, "profile.default_name"))
		}
	}
	return v
}
