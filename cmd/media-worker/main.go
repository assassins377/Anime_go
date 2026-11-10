// Command media-worker обрабатывает очередь media_jobs (ADR 0011): проверяет исходное видео
// (ffprobe + декодирование) и готовит HLS в двух профилях (ADR 0012). Отдельный процесс и пользователь ОС, своя роль БД goanime_worker.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/dbrole"
	"goanime/internal/hls"
	"goanime/internal/logsafe"
	"goanime/internal/mediasrc"
	"goanime/internal/worker"
)

func main() {
	logsafe.Install() // журнал без адресов email (L3 O2, ADR 0028)
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := worker.LoadConfig(os.Getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log := slog.Default()
	if !cfg.Processing {
		log.Warn("обработка выключена (MEDIA_PROCESSING=false): задачи не берутся")
		<-ctx.Done()
		return nil
	}
	for _, p := range []string{cfg.Tools.FFprobe, cfg.Tools.FFmpeg} {
		if fi, err := os.Stat(p); err != nil || fi.IsDir() || fi.Mode()&0o111 == 0 {
			return errors.New("не найден исполняемый файл " + filepath.Base(p) + " (FFPROBE/FFMPEG)")
		}
	}
	store, err := mediasrc.Open(filepath.Join(cfg.MediaDir, "sources"), -1)
	if err != nil {
		return err
	}
	hlsStore, err := hls.Open(filepath.Join(cfg.MediaDir, "hls"))
	if err != nil {
		return err
	}
	pcfg, err := pgxpool.ParseConfig(cfg.DatabaseURL)
	if err != nil {
		return errors.New("invalid WORKER_DATABASE_URL") // DSN не печатается
	}
	pcfg.MaxConns = 3
	pool, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		return errors.New("invalid WORKER_DATABASE_URL")
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return errors.New("БД недоступна")
	}
	// Вне dev воркер не стартует с правами шире своей роли (ADR 0003, 0011).
	if cfg.Env != "dev" {
		if err := dbrole.CheckLeastPrivilege(ctx, pool); err != nil {
			return err
		}
	}
	w := &worker.Worker{DB: pool, Name: worker.Name(), Store: store, Tools: cfg.Tools, Poll: cfg.Poll, Log: log, HLS: hlsStore, Threads: cfg.Threads}
	log.Info("media-worker запущен", "name", w.Name, "sources", store.Dir, "hls", hlsStore.Dir, "threads", cfg.Threads)
	err = w.Run(ctx)
	log.Info("media-worker остановлен")
	return err
}
