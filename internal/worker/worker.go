// Package worker — цикл media-worker (ADR 0011): захват задачи, продление аренды, проверка исходника,
// запись результата только своей задачи. Отмена из админки или замена исходника прерывает обработку.
package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/mediajob"
	"goanime/internal/mediasrc"
	"goanime/internal/probe"
)

// Config — окружение воркера. Секретов приложения (TOTP, почта) здесь нет и быть не должно.
type Config struct {
	Env         string
	DatabaseURL string
	MediaDir    string // APP_MEDIA_DIR; исходники — в <MediaDir>/sources
	Tools       probe.Tools
	Processing  bool // MEDIA_PROCESSING=false — выключатель обработки
	Poll        time.Duration
}

// LoadConfig читает окружение. DSN в ошибки не попадает.
func LoadConfig(getenv func(string) string) (Config, error) {
	c := Config{
		Env:         getenv("APP_ENV"),
		DatabaseURL: getenv("WORKER_DATABASE_URL"),
		MediaDir:    getenv("APP_MEDIA_DIR"),
		Tools:       probe.Tools{FFprobe: getenv("FFPROBE"), FFmpeg: getenv("FFMPEG")},
		Processing:  true,
		Poll:        2 * time.Second,
	}
	if c.Env == "" {
		c.Env = "dev"
	}
	switch c.Env {
	case "dev", "staging", "production":
	default:
		return c, fmt.Errorf("APP_ENV: ожидается dev, staging или production")
	}
	if c.DatabaseURL == "" {
		return c, errors.New("WORKER_DATABASE_URL не задан")
	}
	if c.MediaDir == "" {
		return c, errors.New("APP_MEDIA_DIR не задан")
	}
	if c.Tools.FFprobe == "" {
		c.Tools.FFprobe = "/usr/bin/ffprobe"
	}
	if c.Tools.FFmpeg == "" {
		c.Tools.FFmpeg = "/usr/bin/ffmpeg"
	}
	switch v := strings.ToLower(getenv("MEDIA_PROCESSING")); v {
	case "", "true", "1", "on":
	case "false", "0", "off":
		c.Processing = false
	default:
		return c, fmt.Errorf("MEDIA_PROCESSING: ожидается true или false")
	}
	if v := getenv("MEDIA_POLL_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 100*time.Millisecond || d > time.Minute {
			return c, errors.New("MEDIA_POLL_INTERVAL: от 100ms до 1m")
		}
		c.Poll = d
	}
	return c, nil
}

// DB — пул воркера (*pgxpool.Pool).
type DB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Worker — один процесс обработки, задачи по одной.
type Worker struct {
	DB    DB
	Name  string
	Store *mediasrc.Store
	Tools probe.Tools
	Poll  time.Duration
	Log   *slog.Logger
	// ExtendEvery — период продления аренды (0 — mediajob.ExtendEach).
	ExtendEvery time.Duration
	// Check — подмена проверки (тесты); nil — Tools.Check.
	Check func(ctx context.Context, path, container string) (probe.Summary, error)
}

// Name — имя воркера для locked_by: хост:pid.
func Name() string {
	h, _ := os.Hostname()
	if len(h) > 40 {
		h = h[:40]
	}
	return h + ":" + strconv.Itoa(os.Getpid())
}

func (w *Worker) queue() mediajob.Queue { return mediajob.Queue{Q: db.New(w.DB), Worker: w.Name} }

// Run обрабатывает задачи до отмены ctx.
func (w *Worker) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		did, err := w.Once(ctx)
		if err != nil && ctx.Err() == nil {
			w.Log.Error("очередь", "err", err)
		}
		if !did || err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(w.Poll):
			}
		}
	}
	return nil
}

// Once — одна итерация: false — задач не было.
func (w *Worker) Once(ctx context.Context) (bool, error) {
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	j, expired, err := w.queue().Claim(sctx)
	cancel()
	for _, id := range expired {
		w.Log.Warn("задача завершена: аренда истекла на последней попытке", "job", id)
	}
	if err != nil || j == nil {
		return false, err
	}
	w.Log.Info("задача взята", "job", j.ID, "kind", j.Kind, "attempt", j.Attempt, "max", j.MaxAttempts)
	w.handle(ctx, j)
	return true, nil
}

func (w *Worker) handle(ctx context.Context, j *mediajob.Job) {
	jctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := make(chan struct{})
	go w.heartbeat(jctx, cancel, j.ID, done)
	sum, err := w.process(jctx, j)
	close(done)
	if cause := context.Cause(jctx); errors.Is(cause, mediajob.ErrLost) {
		w.Log.Info("задача прервана: отменена, исходник заменён или аренда перехвачена", "job", j.ID)
		return
	}
	fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer fcancel()
	if err != nil && ctx.Err() != nil {
		// Остановка воркера: задача возвращается в очередь сразу (попытка уже учтена).
		msg := "прервано остановкой воркера"
		_, rerr := db.New(w.DB).WorkerRetryLater(fctx, db.WorkerRetryLaterParams{ID: j.ID, Worker: txt(w.Name), Error: txt(msg)})
		w.Log.Info("задача возвращена в очередь при остановке", "job", j.ID, "err", rerr)
		return
	}
	if err == nil {
		err = w.succeed(fctx, j, sum)
		if err == nil {
			w.Log.Info("задача выполнена", "job", j.ID)
			return
		}
		if errors.Is(err, mediajob.ErrLost) {
			w.Log.Info("результат не записан: задача уже не наша", "job", j.ID)
			return
		}
	}
	retry, ferr := w.queue().Fail(fctx, j, err)
	w.Log.Warn("задача не выполнена", "job", j.ID, "attempt", j.Attempt, "retry", retry, "err", err, "record_err", ferr)
}

// heartbeat продлевает аренду; если задача уже не наша или продлить не удаётся дольше аренды — отмена.
func (w *Worker) heartbeat(ctx context.Context, cancel context.CancelCauseFunc, id int64, done <-chan struct{}) {
	every := w.ExtendEvery
	if every <= 0 {
		every = mediajob.ExtendEach
	}
	t := time.NewTicker(every)
	defer t.Stop()
	lastOK := time.Now()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-t.C:
		}
		ectx, ecancel := context.WithTimeout(ctx, 5*time.Second)
		err := w.queue().Extend(ectx, id)
		ecancel()
		switch {
		case err == nil:
			lastOK = time.Now()
		case errors.Is(err, mediajob.ErrLost):
			cancel(mediajob.ErrLost)
			return
		default:
			w.Log.Warn("аренда не продлена", "job", id, "err", err)
			if time.Since(lastOK) > mediajob.Lease-every/2 {
				cancel(mediajob.ErrLost) // аренда вот-вот истечёт: задачу заберёт другой
				return
			}
		}
	}
}

func (w *Worker) process(ctx context.Context, j *mediajob.Job) (probe.Summary, error) {
	if j.Kind != "probe" {
		return probe.Summary{}, mediajob.Permanent{Msg: "неизвестный вид задачи"}
	}
	src, err := db.New(w.DB).WorkerGetSource(ctx, j.SourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return probe.Summary{}, mediajob.ErrLost
	}
	if err != nil {
		return probe.Summary{}, err
	}
	path, err := w.Store.Path(src.StorageKey)
	if err != nil {
		return probe.Summary{}, mediajob.Permanent{Msg: "неверный ключ исходника"}
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return probe.Summary{}, mediajob.Permanent{Msg: "файл исходника не найден на диске"}
	case err != nil:
		return probe.Summary{}, err
	case fi.Size() != src.SizeBytes:
		return probe.Summary{}, mediajob.Permanent{Msg: "размер файла исходника не совпадает с записью"}
	}
	check := w.Check
	if check == nil {
		check = w.Tools.Check
	}
	return check(ctx, path, src.Container)
}

// succeed — завершение (с проверкой, что задача наша) и сводка одной транзакцией.
func (w *Worker) succeed(ctx context.Context, j *mediajob.Job, sum probe.Summary) error {
	b, err := json.Marshal(sum)
	if err != nil {
		return err
	}
	tx, err := w.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := db.New(tx)
	if err := (mediajob.Queue{Q: q, Worker: w.Name}).Succeed(ctx, j.ID); err != nil {
		return err
	}
	if _, err := q.WorkerSetProbe(ctx, db.WorkerSetProbeParams{ID: j.SourceID, Probe: b}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func txt(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
