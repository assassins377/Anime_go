// Command web runs the Hentaiplus web application.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/article"
	"goanime/internal/auth"
	"goanime/internal/catalog"
	"goanime/internal/comment"
	"goanime/internal/config"
	"goanime/internal/db"
	"goanime/internal/dbrole"
	"goanime/internal/dbtrace"
	"goanime/internal/favorite"
	"goanime/internal/feed"
	"goanime/internal/feedback"
	"goanime/internal/flags"
	"goanime/internal/frame"
	"goanime/internal/geoip"
	"goanime/internal/home"
	"goanime/internal/inactive"
	"goanime/internal/logsafe"
	"goanime/internal/mail"
	"goanime/internal/manage"
	"goanime/internal/metrics"
	"goanime/internal/moderation"
	"goanime/internal/mute"
	"goanime/internal/notify"
	"goanime/internal/oauth"
	"goanime/internal/poster"
	"goanime/internal/ratelimit"
	"goanime/internal/retention"
	"goanime/internal/server"
	"goanime/internal/trending"
	"goanime/internal/viewer"
	"goanime/internal/viewstats"
	"goanime/internal/watchlist"
	"goanime/web/view"
)

func main() {
	logsafe.Install() // журнал без адресов email (L3 O2, ADR 0028)
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fl, err := flags.Load(cfg.FlagsPath)
	if err != nil {
		return err
	}
	n, err := view.LoadPosters(cfg.PostersDir)
	if err != nil {
		slog.Warn("постеры недоступны, используются заглушки", "dir", cfg.PostersDir, "err", err)
	} else if cfg.PostersDir != "" {
		slog.Info("постеры загружены", "count", n)
	}
	deps := server.Deps{QueryTimeout: cfg.QueryTimeout, TrustLoopbackProxy: cfg.TrustLoopbackProxy, BodyLimit: cfg.BodyLimit, Flags: fl, StaticDir: cfg.StaticDir, PostersDir: cfg.PostersDir, SecureCookies: cfg.Env != "dev", BaseURL: cfg.BaseURL, HSTS: cfg.HSTS, ContactEmail: cfg.ContactEmail, AgeKey: cfg.AgeKey, AgeKeyPrevious: cfg.AgeKeyPrevious}
	var pgPool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		pcfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
		if err != nil {
			return errors.New("invalid APP_DATABASE_URL") // do not leak the DSN
		}
		pcfg.ConnConfig.Tracer = &dbtrace.Slow{Threshold: cfg.SlowQuery}
		pool, err := pgxpool.NewWithConfig(ctx, pcfg)
		if err != nil {
			return errors.New("invalid APP_DATABASE_URL") // do not leak the DSN
		}
		defer pool.Close()
		// Вне dev приложение не стартует с правами шире рантайм-роли (ADR 0003).
		if cfg.Env != "dev" {
			if err := dbrole.CheckLeastPrivilege(ctx, pool); err != nil {
				return err
			}
		}
		deps.DB = pool
		pgPool = pool
		if fl.Enabled("social_feed") {
			deps.Feed = feed.Service{DB: pool}
		}
		q := db.New(pool)
		var posters *poster.Store
		var frames *frame.Store
		if cfg.PosterUploadDir != "" {
			if posters, err = poster.Open(cfg.PosterUploadDir); err != nil {
				return err
			}
			deps.PosterUploads = posters.Root
			keys, err := manage.Service{DB: pool}.PosterKeys(ctx)
			if err != nil {
				return errors.New("poster keys: " + err.Error())
			}
			view.SetUploadedPosters(keys)
			slog.Info("загруженные постеры", "count", len(keys))
		}
		if cfg.AvatarUploadDir != "" {
			avatars, err := poster.Open(cfg.AvatarUploadDir)
			if err != nil {
				return err
			}
			deps.Avatars = avatars
			slog.Info("каталог аватаров", "dir", cfg.AvatarUploadDir)
		}
		if cfg.FrameUploadDir != "" {
			frames, err = frame.Open(cfg.FrameUploadDir)
			if err != nil {
				return err
			}
			deps.FrameUploads = frames
			slog.Info("каталог кадров", "dir", cfg.FrameUploadDir)
		}
		// Оценки (ADR 0031): средняя и «Топ по оценкам» только при флаге ratings (L4, по умолчанию выключен).
		ratings := fl.Enabled("ratings")
		deps.Home = home.Service{Q: q, Ratings: ratings, Trending: fl.Enabled("trending_auto")}
		if len(cfg.ViewKey) == 32 {
			deps.ViewKey = cfg.ViewKey
			deps.Views = trending.Service{Q: q}
			n := cfg.RateMaxClients
			if n <= 0 {
				n = 1024
			}
			deps.ViewLimiter = ratelimit.New(1, 20, n, nil)
		}
		deps.Catalog = catalog.Service{Q: q, Facets: &catalog.FacetCache{TTL: cfg.FacetTTL}, Ratings: ratings, Popular: fl.Enabled("popular_sort")}
		deps.Pages = catalog.Service{Q: q, Ratings: ratings, Popular: fl.Enabled("popular_sort")}
		deps.Frames = manage.Service{DB: pool}
		// Обратная связь (ADR 0019): маршруты только при флаге feedback; писем не отправляет.
		deps.Feedback = feedback.Service{DB: pool}
		// Статьи (ADR 0034): маршруты только при флаге articles и аккаунтах зрителей.
		deps.Articles = article.Service{DB: pool}
		if cfg.Admin {
			box, err := auth.NewBox(cfg.TOTPKey)
			if err != nil {
				return err
			}
			as := auth.Service{Q: q, Box: box, Policy: auth.Policy{PasskeyRequired: cfg.PasskeyRequired, FallbackTTL: cfg.FallbackTTL}}
			if cfg.PasskeyRequired {
				slog.Info("ключ доступа обязателен для персонала с ключом; резервный вход по коду", "fallback_ttl", cfg.FallbackTTL.String())
			}
			deps.Admin = as
			// Ключи доступа (ADR 0023): только при заданных APP_WEBAUTHN_RP_ID и APP_WEBAUTHN_ORIGINS.
			if cfg.WebAuthn.RPID != "" {
				pk, err := auth.NewPasskeys(as, pool, cfg.WebAuthn)
				if err != nil {
					return err
				}
				deps.Passkeys = pk
				deps.Enroll = pk // первый ключ по коду из bin/admin passkey-enroll (ADR 0027)
				deps.PasskeyRequired = cfg.PasskeyRequired
				slog.Info("ключи доступа администратора", "rp_id", cfg.WebAuthn.RPID, "origins", len(cfg.WebAuthn.Origins))
			}
			deps.AdminCatalog = manage.Service{DB: pool, Posters: posters, Frames: frames, PublishOff: !cfg.Publication}
			deps.ViewStats = viewstats.Service{Q: q}
			deps.AdminRights = manage.Service{DB: pool}
			deps.AdminStaff = manage.Service{DB: pool} // модераторов создаёт Admin (ADR 0027)
			// AdminFeedback — после настройки почты (Mail, ContactEmail).
			deps.AdminArticles = manage.Service{DB: pool}
			deps.AdminMedia = manage.Service{DB: pool} // только просмотр и повтор/отмена; файлов видео приложение не касается
			// Просмотр (ADR 0013): каталог HLS только на чтение; исходники приложению недоступны.
			deps.Playback = manage.Service{DB: pool}
			deps.PlaybackOff = !cfg.Playback
			if cfg.Playback {
				if deps.HLS, err = server.OpenHLS(cfg.HLSDir); err != nil {
					slog.Warn("каталог HLS недоступен — просмотр выключен", "err", err)
					deps.HLS = nil
				}
			}
			slog.Info("просмотр видео", "on", cfg.Playback && deps.HLS != nil)
			slog.Info("публикация", "on", cfg.Publication)
			// Территории прав (ADR 0022): только локальная база, без сетевых запросов. Нет базы — только права WW.
			if cfg.GeoIPDB != "" {
				g, err := geoip.Open(cfg.GeoIPDB)
				if err != nil {
					return err // настроенная, но испорченная база — не стартуем
				}
				defer g.Close()
				deps.Geo, deps.GeoCredit = g, g.DBIP()
				slog.Info("GeoIP", "type", g.Type, "built", g.Built().Format("2006-01-02"))
			} else {
				slog.Warn("APP_GEOIP_DB не задан — страна зрителя неизвестна, доступен только материал с правами WW")
			}
			// Аккаунты зрителей (ADR 0014): только вместе с админкой (закрытый staging).
			k, from, outbox, addr, user, pass := cfg.MailConfig()
			sender := mail.New(mail.Config{Kind: k, From: from, Outbox: outbox, Addr: addr, User: user, Password: pass})
			deps.AdminFeedback = manage.Service{DB: pool, Mail: sender, ContactEmail: cfg.ContactEmail}
			if st, ok := deps.AdminStaff.(manage.Service); ok {
				st.Mail = sender
				deps.AdminStaff = st
			}
			ms := moderation.Service{DB: pool, NotifyDecisions: fl.Enabled("in_app_notifications")}
			muted := func(ctx context.Context, id int64) (bool, error) {
				return ms.Has(ctx, id, moderation.KindComments)
			}
			vs := viewer.Service{DB: pool, Mail: sender, BaseURL: cfg.BaseURL, LoginBlocker: ms, Sanctions: ms}
			deps.Viewers, deps.AdminViewers, deps.MailOn = vs, vs, sender != nil
			// Вход через Google, Яндекс ID и VK ID (ADR 0090): только провайдеры с ключами из окружения
			// (/root/goanime-oauth.env, 0600); значения ключей в журнал не пишутся.
			if fl.Enabled("oauth_login") {
				set, err := oauth.FromEnv(os.Getenv, cfg.BaseURL)
				if err != nil {
					slog.Error("oauth: настройка провайдеров", "err", err)
					os.Exit(1)
				}
				deps.OAuth = set
				slog.Info("вход через провайдеров", "providers", fmt.Sprint(set.Enabled()))
			}
			fs := &favorite.Service{DB: pool}
			if fl.Enabled("episode_notifications") {
				fs.FollowOnAdd = func(ctx context.Context, q *db.Queries, userID, animeID int64) error {
					return q.FollowAnime(ctx, db.FollowAnimeParams{ViewerID: userID, AnimeID: animeID})
				}
			}
			deps.Favorites = fs
			deps.Watchlist = &watchlist.Service{DB: pool}
			// Письма-предупреждения о неактивности (ADR 0086). Без почты воркер не запускается:
			// задания ждут в очереди, а без отправленного письма учётка не удаляется.
			if sender != nil {
				go (&inactive.Service{DB: pool, Mail: sender, BaseURL: cfg.BaseURL}).Run(ctx)
			}
			epEmail := fl.Enabled("episode_notifications")
			epInApp := fl.Enabled("in_app_notifications")
			if epEmail || epInApp {
				ns := &notify.Service{DB: pool, Mail: sender, BaseURL: cfg.BaseURL, EmailOff: !epEmail, InAppOn: epInApp}
				if epEmail {
					deps.Follows = ns
				}
				if epInApp {
					deps.Notifications = ns
				}
				if cat, ok := deps.AdminCatalog.(manage.Service); ok {
					cat.OnEpisodePublished = ns.RecordRelease
					deps.AdminCatalog = cat
				}
				go ns.Run(ctx)
				slog.Info("уведомления о сериях", "email", epEmail, "in_app", epInApp, "mail", sender != nil)
			}
			deps.Moderation = ms
			deps.Comments = comment.Service{DB: pool, Muted: muted,
				NotifyReplies: fl.Enabled("in_app_notifications"), RespectMutes: fl.Enabled("user_mute")}
			if fl.Enabled("user_mute") {
				deps.Mutes = mute.Service{DB: pool}
			}
			deps.Articles = article.Service{DB: pool, Muted: muted,
				NotifyReplies: fl.Enabled("in_app_notifications"), RespectMutes: fl.Enabled("user_mute")}
			deps.HLSLimiter = ratelimit.New(cfg.HLSRPS, cfg.HLSBurst, cfg.RateMaxClients, nil)
			slog.Info("аккаунты зрителей", "mail", map[bool]string{true: k, false: "off"}[sender != nil])
			slog.Info("admin login enabled (APP_ADMIN=true)")
		}
	} else {
		slog.Warn("APP_DATABASE_URL not set; /readyz unavailable, home is empty")
	}

	var metricsSrv *http.Server
	if cfg.MetricsAddr != "" {
		reg := newMetrics(pgPool, cfg)
		deps.Metrics = reg
		metricsSrv = &http.Server{Addr: cfg.MetricsAddr, Handler: reg, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8 << 10}
		ln, err := net.Listen("tcp", cfg.MetricsAddr)
		if err != nil {
			return err // занятый порт — отказ старта, а не тихо без метрик
		}
		go func() {
			slog.Info("metrics listening (loopback)", "addr", cfg.MetricsAddr)
			if err := metricsSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("metrics listener stopped")
			}
		}()
	}
	if cfg.RateRPS > 0 {
		deps.ListLimiter = ratelimit.New(cfg.RateRPS, cfg.RateBurst, cfg.RateMaxClients, nil).
			WithInitial(cfg.RateNewBurst).
			WithSubnet(ratelimit.New(cfg.RateSubnetRPS, cfg.RateSubnetBurst, cfg.RateMaxClients, nil))
		go logRateStats(deps.ListLimiter, time.Minute)
	}
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           server.New(deps),
		ReadTimeout:       cfg.ReadTimeout,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout(),
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
		MaxHeaderBytes:    64 << 10, // 64 KiB: заголовков больше не бывает у легитимных клиентов
	}
	errCh := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", cfg.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if metricsSrv != nil {
		defer metricsSrv.Close()
	}
	return srv.Shutdown(sctx)
}

// newMetrics — реестр с источниками пула, очереди media-worker и свободного места (ADR 0024).
func newMetrics(pool *pgxpool.Pool, cfg config.Config) *metrics.Registry {
	reg := metrics.New()
	reg.BackupFile = cfg.BackupStatusFile // L3 O4: свежесть бэкапа (ADR 0028)
	reg.Disks = map[string]string{}
	for name, dir := range map[string]string{"hls": cfg.HLSDir, "posters": cfg.PosterUploadDir, "avatars": cfg.AvatarUploadDir, "frames": cfg.FrameUploadDir} {
		if dir != "" {
			reg.Disks[name] = dir
		}
	}
	if pool == nil {
		return reg
	}
	reg.Ready = func(ctx context.Context) bool { return pool.Ping(ctx) == nil }
	reg.Pool = func() metrics.PoolStat {
		s := pool.Stat()
		return metrics.PoolStat{Total: s.TotalConns(), Idle: s.IdleConns(), Acquired: s.AcquiredConns(), Max: s.MaxConns(),
			AcquireCount: s.AcquireCount(), EmptyAcquire: s.EmptyAcquireCount(), Canceled: s.CanceledAcquireCount(),
			AcquireSeconds: s.AcquireDuration().Seconds()}
	}
	q := db.New(pool)
	reg.Queue = func(ctx context.Context) (metrics.QueueStat, error) {
		r, err := q.MediaQueueStats(ctx)
		return metrics.QueueStat{Queued: r.Queued, Processing: r.Processing, ExpiredLeases: r.ExpiredLeases,
			FailedLastHour: r.FailedLastHour, OldestReadySeconds: r.OldestReadySeconds}, err
	}
	reg.Notify = func(ctx context.Context) (metrics.NotifyStat, error) {
		r, err := q.NotifyQueueStats(ctx)
		return metrics.NotifyStat{Queued: r.Queued, Sending: r.Sending, Failed: r.Failed,
			FailedLastHour: r.FailedLastHour, OldestReadySeconds: r.OldestReadySeconds}, err
	}
	reg.PendingOld = func(ctx context.Context) (int64, error) {
		return q.CountOldPendingAvatars(ctx, pgtype.Timestamptz{Time: time.Now().Add(-viewer.PendingStaleAge), Valid: true})
	}
	reg.Retention = func(ctx context.Context) (metrics.RetentionStat, error) {
		st := metrics.RetentionStat{Kinds: retention.Kinds, Deleted: make([]int64, len(retention.Kinds))}
		row, err := q.LastRetentionRun(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			return st, nil
		}
		if err != nil {
			return st, err
		}
		res, err := retention.ParseDetails(row.Details)
		if err != nil {
			return st, err
		}
		st.LastRun = row.At.Time
		st.WarningsFailed = retention.ParseFailed(row.Details)
		for i, k := range retention.Kinds {
			st.Deleted[i] = res[k]
		}
		return st, nil
	}
	return reg
}

// logRateStats — периодическая сводка лимитера (только при изменениях): вытеснения из LRU и 429.
func logRateStats(l *ratelimit.Limiter, every time.Duration) {
	var prev ratelimit.Stats
	for range time.Tick(every) {
		st := l.Stats()
		if st.Evictions == prev.Evictions && st.SubnetEvictions == prev.SubnetEvictions &&
			st.Denied == prev.Denied && st.DeniedSubnet == prev.DeniedSubnet {
			continue
		}
		slog.Info("ratelimit summary", "keys", st.Keys, "subnet_keys", st.SubnetKeys,
			"evictions", st.Evictions, "subnet_evictions", st.SubnetEvictions,
			"denied_ip_429", st.Denied, "denied_subnet_429", st.DeniedSubnet,
			"evictions_delta", st.Evictions-prev.Evictions, "denied_delta", st.Denied+st.DeniedSubnet-prev.Denied-prev.DeniedSubnet)
		prev = st
	}
}
