// Package server wires HTTP routes and middleware.
package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/catalog"
	"goanime/internal/config"
	"goanime/internal/flags"
	"goanime/internal/frame"
	"goanime/internal/geoip"
	"goanime/internal/i18n"
	"goanime/internal/legaltext"
	"goanime/internal/logsafe"
	"goanime/internal/metrics"
	"goanime/internal/oauth"
	"goanime/internal/poster"
	"goanime/internal/ratelimit"
	"goanime/web/templates"
	"goanime/web/view"
)

// Pinger checks database availability.
type Pinger interface {
	Ping(ctx context.Context) error
}

// HomeLoader возвращает DTO главной.
type HomeLoader interface {
	Load(ctx context.Context, country string) (view.Home, error)
}

// CatalogLoader возвращает данные каталога/поиска по проверенному запросу.
type CatalogLoader interface {
	List(ctx context.Context, q catalog.Query) (view.Listing, error)
}

// PagesLoader — страницы тайтла, эпизода и жанров. Отсутствие/черновик → catalog.ErrNotFound.
type PagesLoader interface {
	Anime(ctx context.Context, slug string) (view.AnimePage, error)
	Episode(ctx context.Context, slug string, n int) (view.EpisodePage, error)
	Genres(ctx context.Context) ([]view.Facet, error)
	GenreName(ctx context.Context, slug string) (string, error)
}

// Deps — зависимости сервера. DB и Home могут быть nil (тесты, запуск без БД).
type Deps struct {
	BodyLimit string
	DB        Pinger
	Home      HomeLoader
	Catalog   CatalogLoader
	Pages     PagesLoader
	// SecureCookies — флаг Secure у cookie (всё, кроме APP_ENV=dev).
	SecureCookies bool
	// AgeKey — HMAC-SHA256 для cookie age_ok (32 байта, APP_AGE_KEY). AgeKeyPrevious — предыдущий ключ при ротации.
	AgeKey         []byte
	AgeKeyPrevious []byte
	// BaseURL — внешний адрес для robots.txt/sitemap.xml; HSTS — выдавать HSTS (только за HTTPS).
	BaseURL   string
	HSTS      bool
	Flags     flags.File
	StaticDir string // по умолчанию web/static
	// PostersDir — каталог постеров (APP_POSTERS_DIR); отдаются по /media/posters/ за ageGate.
	PostersDir string
	// ListLimiter — лимит частоты по IP для /catalog, /search, /genres/:slug, /years/:year (nil — без лимита).
	ListLimiter *ratelimit.Limiter
	// TrustLoopbackProxy — брать IP из X-Forwarded-For, если соединение с loopback (Caddy на том же хосте).
	TrustLoopbackProxy bool
	// Admin — вход администратора (APP_ADMIN=true, ADR 0005); nil — /login, /logout, /admin не регистрируются.
	Admin AdminAuth
	// AdminCatalog — админка каталога и журнал (ADR 0007); маршруты есть при Admin != nil, без каталога — 503.
	AdminCatalog AdminCatalog
	// AdminMedia — исходное видео и задачи media-worker (ADR 0011); nil — раздела «Видео» нет.
	AdminMedia AdminMedia
	// AdminRights — записи прав на материал (ADR 0015); nil — раздела нет.
	AdminRights AdminRights
	// Passkeys — ключи доступа администратора (APP_WEBAUTHN_*, ADR 0023); nil — только TOTP.
	Passkeys AdminPasskeys
	// Enroll — регистрация первого ключа по коду из bin/admin passkey-enroll (ADR 0027); nil — маршрутов /admin/enroll нет.
	Enroll AdminEnroll
	// PasskeyRequired — APP_ADMIN_PASSKEY_REQUIRED (ADR 0027): учётка с ключом входит только ключом.
	PasskeyRequired bool
	// AdminStaff — учётки персонала: создание модераторов (ADR 0027); nil — раздела нет.
	AdminStaff AdminStaff
	// Playback — готовность HLS эпизода; HLS — каталог готового HLS (APP_HLS_DIR, только чтение);
	// PlaybackOff — выключатель просмотра APP_PLAYBACK=false (ADR 0013).
	Playback Playback
	// Geo — локальная GeoIP-база (APP_GEOIP_DB, ADR 0022); nil — страна всегда неизвестна (только права WW).
	Geo geoip.Resolver
	// GeoCredit — показать у плеера ссылку на DB-IP (условие CC BY 4.0 базы DB-IP Lite).
	GeoCredit   bool
	HLS         *os.Root
	PlaybackOff bool
	// PosterUploads — каталог загруженных постеров <key>.webp (APP_POSTER_UPLOAD_DIR; nil — нет).
	PosterUploads *os.Root
	// Avatars — каталог аватаров <key>.webp (APP_AVATAR_UPLOAD_DIR; nil — загрузка выключена; ADR 0054).
	Avatars *poster.Store
	// FrameUploads — каталог кадров тайтла (APP_FRAME_UPLOAD_DIR; nil — загрузка выключена; ADR 0073).
	FrameUploads *frame.Store
	// Frames — чтение кадров и проверка публичных прав (ADR 0073); nil — блока и выдачи нет.
	Frames PublicFrames
	// QueryTimeout — предел времени на загрузку данных страницы (по умолчанию 3 с).
	QueryTimeout time.Duration
	// Viewers — аккаунты зрителей (ADR 0014; только вместе с Admin); AdminViewers — приглашения в админке;
	// MailOn — почта настроена (иначе ссылку приглашения администратор передаёт сам).
	Viewers      ViewerAuth
	AdminViewers AdminViewers
	// Follows — подписка на тайтл и отписка от писем (ADR 0052); маршруты только при флаге.
	Follows EpisodeNotify
	// Notifications — уведомления на сайте (ADR 0092); колокольчик и маршруты только при флаге.
	Notifications InAppNotifications
	// Mutes — пользовательский mute комментариев (ADR 0094); кнопки и маршруты только при флаге.
	Mutes UserMutes
	// Feed — социальная лента активности (ADR 0097); /feed и ссылка в шапке только при флаге social_feed.
	Feed ActivityFeed
	// Favorites — избранное (ADR 0056); маршруты только при флаге.
	Favorites Favorites
	// Watchlist — список «Буду смотреть» (ADR 0080); маршруты только при флаге.
	Watchlist Watchlist
	// SelfService — выгрузка своих данных и удаление аккаунта (ADR 0087); nil — берётся из Viewers,
	// если он умеет. Маршруты только при флаге account_self_service.
	SelfService ViewerSelfService
	// OAuth — провайдеры входа с ключами (APP_OAUTH_*, ADR 0090); ViewerOAuth — сервис (nil — из Viewers).
	// Маршруты /account/oauth/… только при флаге oauth_login и хотя бы одном провайдере.
	OAuth       oauth.Set
	ViewerOAuth ViewerOAuth
	// ViewStats — статистика просмотров в админке (ADR 0060); маршруты только при флаге.
	ViewStats ViewStats
	MailOn    bool
	// Watch — прогресс и история просмотра (ADR 0017); nil — берётся из Viewers, если он умеет.
	Watch WatchHistory
	// HLSLimiter — лимит запросов HLS на сессию/IP (nil — без лимита).
	HLSLimiter *ratelimit.Limiter
	// ContactEmail — контакт владельца на /help, /privacy, /terms (APP_CONTACT_EMAIL, проверен config); пусто — не выводится.
	ContactEmail string
	// Feedback — приём обращений (ADR 0019); маршруты /feedback только при флаге feedback.
	// AdminFeedback — очередь обращений в админке (только вместе с Admin).
	Feedback      FeedbackSubmitter
	AdminFeedback AdminFeedback
	// Articles — публичный раздел «Статьи» (ADR 0034); маршруты только при флаге articles, аккаунтах зрителей и Admin.
	// AdminArticles — редактор и очередь комментариев (только Admin, CapArticles).
	Articles      Articles
	AdminArticles AdminArticles
	// Comments — комментарии к сериям (флаг episode_comments, ADR 0036).
	Comments EpisodeComments
	// Moderation — жалобы, санкции, апелляции (флаг moderation; проверка санкций — всегда).
	Moderation Moderator
	// Metrics — счётчики HTTP (ADR 0024); nil — не собираются. Отдаются отдельным loopback-listener, не здесь.
	Metrics *metrics.Registry
	// Ratings — оценки зрителя (ADR 0031, флаг ratings); nil — берётся из Viewers, если он умеет.
	// RatingLimiter — лимит записи оценок на зрителя (nil — встроенный: 1 в 3 с, запас 10).
	Ratings       ViewerRatings
	RatingLimiter *ratelimit.Limiter
	// Views — запись уникального просмотра для «В тренде» (ADR 0040); nil — маршрут отвечает без записи.
	// ViewKey — HMAC (32 байта); иначе события не пишутся. ViewLimiter — частота маяка на IP (nil — без лимита).
	Views       ViewRecorder
	ViewKey     []byte
	ViewLimiter *ratelimit.Limiter
}

// ViewRecorder записывает не более одного зачёта на зрителя, тайтл и сутки UTC.
type ViewRecorder interface {
	Record(ctx context.Context, episodeID int64, country string, viewerHash []byte) (playable, recorded bool, err error)
}

// ViewFlags переводит config/flags.yaml в флаги шаблонов.
func ViewFlags(f flags.File) view.Flags {
	return view.Flags{
		SiteNotice:           f.Enabled("site_notice"),
		AuthUI:               f.Enabled("auth_ui"),
		Feedback:             f.Enabled("feedback"),
		I18nEN:               f.Enabled("i18n_en"),
		Articles:             f.Enabled("articles"),
		Ratings:              f.Enabled("ratings"),
		OpenRegistration:     f.Enabled("open_registration"),
		EpisodeComments:      f.Enabled("episode_comments"),
		Moderation:           f.Enabled("moderation"),
		TrendingAuto:         f.Enabled("trending_auto"),
		WatchProgress:        f.Enabled("watch_progress"),
		CatalogFilters:       f.Enabled("catalog_filters"),
		PWA:                  f.Enabled("pwa"),
		FeedbackReplies:      f.Enabled("feedback_replies"),
		EpisodeNotifications: f.Enabled("episode_notifications"),
		PublicProfiles:       f.Enabled("public_profiles"),
		AvatarPremoderation:  f.Enabled("avatar_premoderation"),
		Favorites:            f.Enabled("favorites"),
		Watchlist:            f.Enabled("watchlist"),
		PopularSort:          f.Enabled("popular_sort"),
		TitleFrames:          f.Enabled("title_frames"),
		AccountSelfService:   f.Enabled("account_self_service"),
		OAuthLogin:           f.Enabled("oauth_login"),
		InAppNotifications:   f.Enabled("in_app_notifications"),
		UserMute:             f.Enabled("user_mute"),
		SocialFeed:           f.Enabled("social_feed"),
	}
}

// New builds the Echo instance.
func New(d Deps) *echo.Echo {
	if d.BodyLimit == "" {
		d.BodyLimit = "1M"
	}
	if d.StaticDir == "" {
		d.StaticDir = "web/static"
	}
	if b, err := os.ReadFile(filepath.Join(d.StaticDir, "app.css")); err == nil {
		sum := sha256.Sum256(b)
		view.AssetVersion = hex.EncodeToString(sum[:5])
	}
	if b, err := os.ReadFile(filepath.Join(d.StaticDir, "passkey.js")); err == nil {
		sum := sha256.Sum256(b)
		view.PasskeyVersion = hex.EncodeToString(sum[:5])
	}
	if b, err := os.ReadFile(filepath.Join(d.StaticDir, "player.js")); err == nil {
		sum := sha256.Sum256(b)
		view.PlayerVersion = hex.EncodeToString(sum[:5])
	}
	if b, err := os.ReadFile(filepath.Join(d.StaticDir, "pwa.js")); err == nil {
		sum := sha256.Sum256(b)
		view.PWAVersion = hex.EncodeToString(sum[:5])
	}
	if b, err := os.ReadFile(filepath.Join(d.StaticDir, "frames.js")); err == nil {
		sum := sha256.Sum256(b)
		view.FramesVersion = hex.EncodeToString(sum[:5])
	}
	if d.QueryTimeout <= 0 {
		d.QueryTimeout = 3 * time.Second
	}
	if d.Watch == nil {
		if w, ok := d.Viewers.(WatchHistory); ok {
			d.Watch = w
		}
	}
	if d.Ratings == nil {
		if r, ok := d.Viewers.(ViewerRatings); ok {
			d.Ratings = r
		}
	}
	vf := ViewFlags(d.Flags)
	e := echo.New()
	e.Logger = logsafe.New(os.Stderr, slog.LevelInfo) // журнал Echo без адресов email (L3 O2)
	e.Pre(headAsGet)
	if d.Metrics != nil {
		e.Use(d.Metrics.Middleware)
	}
	e.Use(staticCacheControl)
	e.Use(middleware.Recover())
	// Заголовки безопасности — раньше BodyLimit: страница ошибки 413 тоже отдаётся с CSP и запретом фреймов.
	e.Use(securityHeaders(d.HSTS))
	// Загрузка постера (админка) — свой предел (posterLimit), остальное — общий BodyLimit.
	limit, err := config.BodyLimitBytes(d.BodyLimit)
	if err != nil {
		panic(err)
	}
	e.Use(middleware.BodyLimitWithConfig(middleware.BodyLimitConfig{LimitBytes: limit, Skipper: isOversizedUpload}))
	e.Use(langAware(vf.I18nEN, d.Flags.Enabled("i18n_en_content")))
	e.Use(ageGate(ageBarrier{key: d.AgeKey, prev: d.AgeKeyPrevious}))
	if vf.AuthUI && d.Viewers != nil && d.Admin != nil {
		e.Use(headerViewer(d))
	}
	e.HTTPErrorHandler = errorHandler(vf)

	// Liveness — только «процесс отвечает»: без БД и внешних сервисов, чтобы их сбой не вызывал перезапусков.
	e.GET("/livez", func(c *echo.Context) error {
		probeHeaders(c)
		return c.String(http.StatusOK, "ok")
	})
	// Readiness — БД (единственная критическая зависимость публичных страниц), не дольше 2 с; без деталей ошибки.
	e.GET("/readyz", func(c *echo.Context) error {
		probeHeaders(c)
		if d.DB == nil {
			return c.String(http.StatusServiceUnavailable, "db not configured")
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
		defer cancel()
		if err := d.DB.Ping(ctx); err != nil {
			c.Logger().Error("readyz: db ping failed")
			return c.String(http.StatusServiceUnavailable, "db unavailable")
		}
		return c.String(http.StatusOK, "ok")
	})
	home := func(c *echo.Context) error {
		var h view.Home
		if d.Home != nil {
			ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
			defer cancel()
			loaded, err := d.Home.Load(ctx, viewerCountry(c.Request(), d))
			if err != nil {
				// БД недоступна или схема не применена: пустая главная (200), ошибка в лог; /readyz отдаёт 503.
				slog.Error("home: load failed, rendering empty home", "err", err)
			} else {
				h = loaded
			}
		}
		personalized := fillContinue(c, d, &h)
		setHomeCache(c, personalized, d.Flags.Enabled("trending_auto"))
		if personalized {
			h.CSRF = viewerCSRFToken(c)
		}
		return render(c, http.StatusOK, templates.Home(view.Page{Title: lt(c, "page.home"), Flags: vf, Section: "home"}, h))
	}
	// CSRF на главной только для вошедшего: гостевой ответ кэшируется публично и не должен нести Set-Cookie.
	if d.Viewers != nil && d.Admin != nil {
		e.GET("/", home, viewerCSRF(d.SecureCookies, func(c *echo.Context) bool {
			_, ok := viewerSession(c, d)
			return !ok
		}))
	} else {
		e.GET("/", home)
	}
	// listing: каталог, поиск, жанр и год. fix задаёт фильтр из пути.
	listing := func(action string, fix func(c *echo.Context, q *catalog.Query) (string, error)) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if d.ListLimiter != nil {
				if ok, wait := d.ListLimiter.Allow(ratelimit.ClientIP(c.Request(), d.TrustLoopbackProxy)); !ok {
					c.Response().Header().Set("Retry-After", ratelimit.RetryAfterSeconds(wait))
					return echo.NewHTTPError(http.StatusTooManyRequests, "")
				}
			}
			q, err := catalog.Parse(c.QueryParams())
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			catalog.ApplySortFlag(&q, vf.Ratings, vf.PopularSort)
			catalog.ApplyFiltersFlag(&q, vf.CatalogFilters)
			ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
			defer cancel()
			title := lt(c, "page.catalog")
			if action == "/search" {
				title = lt(c, "page.search")
			}
			act := action
			if fix != nil {
				if title, err = fix(c, &q); err != nil {
					return err
				}
				act = c.Request().URL.Path
			}
			var l view.Listing
			if d.Catalog != nil && !(action == "/search" && q.Q == "") {
				if l, err = d.Catalog.List(ctx, q); err != nil {
					return err // → 500 без деталей
				}
			}
			cp := catalog.BuildPage(ctx, act, q, l, vf.Ratings, vf.PopularSort)
			cp.Heading = title
			section := "catalog"
			if action == "/search" && fix == nil {
				section = "search" // в меню нет пункта «Поиск»: ничего не подсвечиваем
				cp.Lead = lt(c, "search.lead")
			}
			setPWAPublicCache(c, vf.PWA)
			return render(c, http.StatusOK, templates.Catalog(view.Page{Title: title, Flags: vf, Section: section}, cp))
		}
	}
	notFound := echo.NewHTTPError(http.StatusNotFound, "")
	pageErr := func(err error) error {
		if errors.Is(err, catalog.ErrNotFound) {
			return notFound
		}
		return err
	}
	withPages := func(h func(c *echo.Context, ctx context.Context, p PagesLoader) error) echo.HandlerFunc {
		return func(c *echo.Context) error {
			if d.Pages == nil {
				return notFound
			}
			ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
			defer cancel()
			return h(c, ctx, d.Pages)
		}
	}
	e.GET("/catalog", listing("/catalog", nil))
	e.GET("/search", listing("/search", nil))
	e.GET("/genres", withPages(func(c *echo.Context, ctx context.Context, p PagesLoader) error {
		gs, err := p.Genres(ctx)
		if err != nil {
			return err
		}
		setPWAPublicCache(c, vf.PWA)
		return render(c, http.StatusOK, templates.Genres(view.Page{Title: lt(c, "page.genres"), Flags: vf, Section: "genres"}, gs))
	}))
	e.GET("/genres/:slug", listing("/catalog", func(c *echo.Context, q *catalog.Query) (string, error) {
		slug := c.Param("slug")
		if !catalog.ValidGenreSlug(slug) || d.Pages == nil {
			return "", notFound
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		name, err := d.Pages.GenreName(ctx, slug)
		if err != nil {
			return "", pageErr(err)
		}
		q.Genre = slug
		q.Genres = []string{slug}
		return lt(c, "page.genre", name), nil
	}))
	e.GET("/years/:year", listing("/catalog", func(c *echo.Context, q *catalog.Query) (string, error) {
		y, ok := catalog.ParseIntStrict(c.Param("year"), catalog.MinYear, catalog.MaxYear)
		if !ok {
			return "", notFound
		}
		q.Year = y
		q.YearFrom, q.YearTo = 0, 0
		return lt(c, "page.year", c.Param("year")), nil
	}))
	animePage := withPages(func(c *echo.Context, ctx context.Context, p PagesLoader) error {
		slug := c.Param("slug")
		if !catalog.ValidAnimeSlug(slug) {
			return notFound
		}
		a, err := p.Anime(ctx, slug)
		if err != nil {
			return pageErr(err)
		}
		if vf.Ratings && a.Rating.On {
			ratingFor(c, d, &a)
		} else {
			a.Rating = view.RatingBlock{} // флаг выключен — блока нет, даже если загрузчик его заполнил
		}
		fillTitleProgress(c, d, vf, &a)
		fillTitleFollow(c, d, vf, &a)
		fillTitleFavorite(c, d, vf, &a)
		fillTitleWatchlist(c, d, vf, &a)
		fillTitleFrames(c, d, vf, &a)
		setPWAPublicCache(c, vf.PWA)
		return render(c, http.StatusOK, templates.Anime(view.Page{Title: a.Title, Flags: vf, Section: "catalog", Description: a.Synopsis}, a))
	})
	// Токен формы оценки / очистки прогресса — только вошедшему: гостевой ответ без Set-Cookie (ADR 0031, ADR 0044).
	if ratingsOn(vf, d) || watchProgressOn(vf, d) || followsOn(vf, d) || favoritesOn(vf, d) || watchlistOn(vf, d) {
		e.GET("/anime/:slug", animePage, viewerCSRF(d.SecureCookies, func(c *echo.Context) bool {
			_, ok := viewerSession(c, d)
			return !ok
		}))
	} else {
		e.GET("/anime/:slug", animePage)
	}
	episodePage := withPages(func(c *echo.Context, ctx context.Context, p PagesLoader) error {
		slug := c.Param("slug")
		n, ok := catalog.ParseIntStrict(c.Param("n"), 1, 10000)
		if !catalog.ValidAnimeSlug(slug) || !ok {
			return notFound
		}
		ep, err := p.Episode(ctx, slug, n)
		if err != nil {
			return pageErr(err)
		}
		ep.Player = playerFor(c, d, ep.ID)
		if commentsOn(vf, d) {
			commentsFor(c, d, &ep)
		} else {
			ep.Comments = view.CommentThread{}
		}
		return render(c, http.StatusOK, templates.Episode(view.Page{Title: ep.AnimeTitle, Flags: vf, Section: "catalog"}, ep))
	})
	if commentsOn(vf, d) {
		e.GET("/anime/:slug/episodes/:n", episodePage, commentsCSRF(d.SecureCookies, commentsSkipGuest(d)))
	} else {
		e.GET("/anime/:slug/episodes/:n", episodePage)
	}
	for path, titleKey := range map[string]string{"/help": "page.help", "/privacy": "page.privacy", "/terms": "page.terms"} {
		kind, key, descKey := path[1:], titleKey, "meta."+path[1:]
		var doc view.LegalDoc
		if kind != "help" {
			// Тексты /privacy и /terms — встроенный Markdown (internal/legaltext); сборка без них невозможна.
			ld, err := legaltext.Render(kind, d.ContactEmail)
			if err != nil {
				panic(err)
			}
			doc.HTML = ld.HTML
			for _, it := range ld.TOC {
				doc.TOC = append(doc.TOC, view.LegalTOCItem{ID: it.ID, Title: it.Title})
			}
		}
		e.GET(path, func(c *echo.Context) error {
			return render(c, http.StatusOK, templates.Legal(view.Page{Title: lt(c, key), Flags: vf, Indexable: true, Description: lt(c, descKey)}, kind, d.ContactEmail, doc))
		})
	}
	registerAge(e, vf, d.SecureCookies, ageBarrier{key: d.AgeKey, prev: d.AgeKeyPrevious})
	registerLang(e, vf, d)
	registerAdmin(e, vf, d)
	registerViewer(e, vf, d)
	registerFeedback(e, vf, d)
	registerArticles(e, vf, d)
	registerEpisodeComments(e, vf, d)
	registerViews(e, d)
	registerSEO(e, d.BaseURL)
	registerPWA(e, vf, d)
	e.Static("/static", d.StaticDir)
	registerPosters(e, d.PostersDir, d.PosterUploads)
	registerFrames(e, vf, d)
	registerPublicProfiles(e, vf, d)
	registerSocialFeed(e, vf, d)
	if vf.PublicProfiles {
		registerAvatars(e, d.Avatars)
	}
	registerHLS(e, d)
	if d.Metrics != nil {
		d.Metrics.SetRoutes(e)
	}
	return e
}

// probeHeaders: ответы проб не кэшируются и не индексируются.
func probeHeaders(c *echo.Context) {
	h := c.Response().Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
}

func render(c *echo.Context, code int, t templ.Component) error {
	// Рендер в буфер: ошибка шаблона превращается в 500, а не в обрезанную страницу с 200.
	var buf bytes.Buffer
	if err := t.Render(c.Request().Context(), &buf); err != nil {
		return err
	}
	return c.HTMLBlob(code, buf.Bytes())
}

// headAsGet обслуживает HEAD обработчиками GET без тела ответа (мониторинг, краулеры, кэши).
func headAsGet(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		if r.Method == http.MethodHead {
			r.Method = http.MethodGet
			c.SetResponse(headWriter{c.Response()})
		}
		return next(c)
	}
}

type headWriter struct{ http.ResponseWriter }

func (w headWriter) Write(b []byte) (int, error) { return len(b), nil }

// Unwrap сохраняет цепочку до *echo.Response (статус, Committed) для обработчика ошибок и метрик.
func (w headWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// errorHandler отдаёт HTML-страницы 404/405/500 без внутренних деталей.
func errorHandler(vf view.Flags) echo.HTTPErrorHandler {
	return func(c *echo.Context, err error) {
		if resp, _ := echo.UnwrapResponse(c.Response()); resp != nil && resp.Committed {
			return
		}
		// StatusCode покрывает и *HTTPError, и сторожевые ErrNotFound/ErrMethodNotAllowed роутера v5.
		code := echo.StatusCode(err)
		if code == 0 {
			if dbUnavailable(err) {
				code = http.StatusServiceUnavailable
				c.Response().Header().Set("Retry-After", RetryAfterSeconds)
			} else {
				code = http.StatusInternalServerError
			}
		}
		title, msg := lt(c, "err.500.title"), lt(c, "err.500.body")
		switch code {
		case http.StatusNotFound:
			title, msg = lt(c, "err.404.title"), lt(c, "err.404.body")
		case http.StatusMethodNotAllowed:
			title, msg = lt(c, "err.405.title"), lt(c, "err.405.body")
		case http.StatusServiceUnavailable:
			title, msg = lt(c, "err.503.title"), lt(c, "err.503.body")
		case http.StatusForbidden:
			title, msg = lt(c, "err.403.title"), lt(c, "err.403.body")
		case http.StatusBadRequest:
			title, msg = lt(c, "err.400.title"), lt(c, "err.400.body")
		case http.StatusTooManyRequests:
			title, msg = lt(c, "err.429.title"), lt(c, "err.429.body")
		case http.StatusRequestEntityTooLarge:
			title, msg = lt(c, "err.413.title"), lt(c, "err.413.body")
		}
		if code >= 500 {
			slog.Error("request failed", "path", c.Path(), "err", err)
		}
		// Не включаем запрашиваемый путь в переключатель языка: иначе 404 черновика
		// отличался бы от 404 несуществующего тайтла (next=.../draft-...).
		req := c.Request()
		c.SetRequest(req.WithContext(i18n.With(req.Context(), i18n.LangFrom(req.Context()), "/")))
		if err := render(c, code, templates.Error(view.Page{Title: title, Flags: vf}, code, msg)); err != nil {
			slog.Error("error page render failed", "err", err)
			_ = c.String(code, title)
		}
	}
}

// CSP: только собственные ресурсы, без inline (правило R9). media/worker blob: — под hls.js (docs/research/player.md).
// worker-src 'self' также покрывает service worker того же происхождения (ADR 0048).
const CSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; font-src 'self'; " +
	"media-src 'self' blob:; worker-src 'self' blob:; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"form-action 'self'; frame-ancestors 'none'"

// PermissionsPolicy отключает ненужные API браузера.
const PermissionsPolicy = "camera=(), microphone=(), geolocation=(), payment=(), usb=()"

// securityHeaders выставляет заголовки безопасности. HSTS — только если включён и запрос пришёл по HTTPS
// (TLS напрямую или X-Forwarded-Proto от Caddy; приложение слушает только 127.0.0.1).
func securityHeaders(hsts bool) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			h := c.Response().Header()
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Content-Security-Policy", CSP)
			h.Set("Permissions-Policy", PermissionsPolicy)
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			r := c.Request()
			if hsts && (r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https") {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			return next(c)
		}
	}
}

// staticCacheControl: версионированные ресурсы (/static/...?v=хеш) кэшируются надолго, прочие — с ревалидацией.
func staticCacheControl(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if strings.HasPrefix(c.Request().URL.Path, "/static/") {
			if c.QueryParam("v") != "" {
				c.Response().Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				c.Response().Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
			}
		}
		return next(c)
	}
}
