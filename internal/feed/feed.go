// Package feed — социальная лента активности (L5, ADR 0097, флаг social_feed): новые серии, видимые
// комментарии серий и статей, открытое избранное зрителей с открытым профилем и опубликованные статьи.
// Только чтение существующих таблиц (без миграции). Личных сообщений нет.
package feed

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"goanime/internal/db"
)

// Виды записей ленты.
const (
	KindEpisode        = "episode"
	KindEpisodeComment = "episode_comment"
	KindArticleComment = "article_comment"
	KindFavorite       = "favorite"
	KindArticle        = "article"
)

// SnippetRunes — длина фрагмента комментария в ленте.
const SnippetRunes = 200

// Sources — какие источники включены (по флагам источников) и параметры посетителя.
type Sources struct {
	Episodes        bool
	EpisodeComments bool
	ArticleComments bool
	Favorites       bool
	Articles        bool
	// Profiles — флаг public_profiles: ссылка на /u/{код} только тогда.
	Profiles bool
	// ViewerID — вошедший зритель (для user_mute) или 0.
	ViewerID int64
	Country  string
}

// Item — запись ленты (только публичные поля; без почты и внутренних id зрителей).
type Item struct {
	Kind                                      string
	At                                        time.Time
	CommentID                                 int64 // id комментария для якоря #c{id}; 0 у остальных видов
	AnimeSlug, AnimeTitle, AnimeTitleEn       string
	EpisodeNumber                             int
	EpisodeTitle, EpisodeTitleEn              string
	ArticleSlug, ArticleTitle, ArticleTitleEn string
	Snippet                                   string
	Nickname                                  string
	PublicID                                  string
	AvatarKey                                 string // одобренный аватар; только при открытом профиле
}

// Service — чтение ленты.
type Service struct {
	DB interface{ db.DBTX }
}

func (s Service) q() *db.Queries { return db.New(s.DB) }

type row struct {
	Kind, AnimeSlug, AnimeTitle, AnimeTitleEn string
	EpisodeTitle, EpisodeTitleEn              string
	ArticleSlug, ArticleTitle, ArticleTitleEn string
	Body, Nickname, PublicID, AvatarKey       string
	EpisodeNumber                             int32
	ItemID                                    int64
	At                                        time.Time
}

// List — страница ленты (новые сверху) и признак следующей страницы.
func (s Service) List(ctx context.Context, src Sources, page, perPage int) ([]Item, bool, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = 20
	}
	need := page*perPage + 1
	lim := int32(need)
	q := s.q()
	var all []row

	eps, err := q.ListFeedEpisodes(ctx, db.ListFeedEpisodesParams{Enabled: src.Episodes, Country: src.Country, Lim: lim})
	if err != nil {
		return nil, false, fmt.Errorf("feed: episodes: %w", err)
	}
	for _, r := range eps {
		all = append(all, row{Kind: r.Kind, At: r.At.Time, ItemID: r.ItemID, AnimeSlug: r.AnimeSlug, AnimeTitle: r.AnimeTitle, AnimeTitleEn: r.AnimeTitleEn,
			EpisodeNumber: r.EpisodeNumber, EpisodeTitle: r.EpisodeTitle, EpisodeTitleEn: r.EpisodeTitleEn})
	}
	ecs, err := q.ListFeedEpisodeComments(ctx, db.ListFeedEpisodeCommentsParams{Profiles: src.Profiles, Enabled: src.EpisodeComments, ViewerID: src.ViewerID, Country: src.Country, Lim: lim})
	if err != nil {
		return nil, false, fmt.Errorf("feed: episode comments: %w", err)
	}
	for _, r := range ecs {
		all = append(all, row{Kind: r.Kind, At: r.At.Time, ItemID: r.ItemID, AnimeSlug: r.AnimeSlug, AnimeTitle: r.AnimeTitle, AnimeTitleEn: r.AnimeTitleEn,
			EpisodeNumber: r.EpisodeNumber, EpisodeTitle: r.EpisodeTitle, EpisodeTitleEn: r.EpisodeTitleEn, Body: r.Body, Nickname: r.Nickname, PublicID: r.PublicID, AvatarKey: r.AvatarKey})
	}
	acs, err := q.ListFeedArticleComments(ctx, db.ListFeedArticleCommentsParams{Profiles: src.Profiles, Enabled: src.ArticleComments, ViewerID: src.ViewerID, Lim: lim})
	if err != nil {
		return nil, false, fmt.Errorf("feed: article comments: %w", err)
	}
	for _, r := range acs {
		all = append(all, row{Kind: r.Kind, At: r.At.Time, ItemID: r.ItemID, ArticleSlug: r.ArticleSlug, ArticleTitle: r.ArticleTitle, ArticleTitleEn: r.ArticleTitleEn,
			Body: r.Body, Nickname: r.Nickname, PublicID: r.PublicID, AvatarKey: r.AvatarKey})
	}
	favs, err := q.ListFeedFavorites(ctx, db.ListFeedFavoritesParams{Profiles: src.Profiles, Enabled: src.Favorites, ViewerID: src.ViewerID, Country: src.Country, Lim: lim})
	if err != nil {
		return nil, false, fmt.Errorf("feed: favorites: %w", err)
	}
	for _, r := range favs {
		all = append(all, row{Kind: r.Kind, At: r.At.Time, ItemID: r.ItemID, AnimeSlug: r.AnimeSlug, AnimeTitle: r.AnimeTitle, AnimeTitleEn: r.AnimeTitleEn,
			Nickname: r.Nickname, PublicID: r.PublicID, AvatarKey: r.AvatarKey})
	}
	arts, err := q.ListFeedArticles(ctx, db.ListFeedArticlesParams{Enabled: src.Articles, Lim: lim})
	if err != nil {
		return nil, false, fmt.Errorf("feed: articles: %w", err)
	}
	for _, r := range arts {
		all = append(all, row{Kind: r.Kind, At: r.At.Time, ItemID: r.ItemID, ArticleSlug: r.ArticleSlug, ArticleTitle: r.ArticleTitle, ArticleTitleEn: r.ArticleTitleEn})
	}

	sort.SliceStable(all, func(i, j int) bool {
		if !all[i].At.Equal(all[j].At) {
			return all[i].At.After(all[j].At)
		}
		if all[i].Kind != all[j].Kind {
			return all[i].Kind < all[j].Kind
		}
		return all[i].ItemID > all[j].ItemID
	})
	start := (page - 1) * perPage
	if start >= len(all) {
		return []Item{}, false, nil
	}
	end := start + perPage
	more := len(all) > end
	if end > len(all) {
		end = len(all)
	}
	out := make([]Item, 0, end-start)
	for _, r := range all[start:end] {
		it := Item{Kind: r.Kind, At: r.At,
			AnimeSlug: r.AnimeSlug, AnimeTitle: r.AnimeTitle, AnimeTitleEn: r.AnimeTitleEn,
			EpisodeNumber: int(r.EpisodeNumber), EpisodeTitle: r.EpisodeTitle, EpisodeTitleEn: r.EpisodeTitleEn,
			ArticleSlug: r.ArticleSlug, ArticleTitle: r.ArticleTitle, ArticleTitleEn: r.ArticleTitleEn,
			Snippet: Snippet(r.Body), Nickname: r.Nickname, PublicID: r.PublicID, AvatarKey: r.AvatarKey}
		if r.Kind == KindEpisodeComment || r.Kind == KindArticleComment {
			it.CommentID = r.ItemID
		}
		out = append(out, it)
	}
	return out, more, nil
}

// Snippet — короткий простой текст комментария: пробелы схлопнуты, обрезка по рунам. Экранирует templ.
func Snippet(body string) string {
	s := strings.Join(strings.Fields(body), " ")
	if utf8.RuneCountInString(s) <= SnippetRunes {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:SnippetRunes]), " ") + "…"
}
