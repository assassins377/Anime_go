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
	"goanime/internal/hls"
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
	Threads     int // MEDIA_THREADS: потоки x264, 1–8 (по умолчанию 1)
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
		Threads:     1,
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
	if v := getenv("MEDIA_THREADS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 8 {
			return c, errors.New("MEDIA_THREADS: от 1 до 8")
		}
		c.Threads = n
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
	// HLS — каталог готового HLS (<APP_MEDIA_DIR>/hls); nil — задачи hls завершаются ошибкой,
	// и после проверки HLS не ставится.
	HLS *hls.Store
	// Threads — потоки x264 (MEDIA_THREADS, по умолчанию 1: сервер 1 CPU).
	Threads int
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

// outcome — результат обработки: apply пишется в БД одной транзакцией с завершением задачи;
// after — после фиксации (удаление прежнего HLS); undo — если результат не записан.
type outcome struct {
	apply func(ctx context.Context, q *db.Queries) error
	after func()
	undo  func()
}

func (o outcome) rollback() {
	if o.undo != nil {
		o.undo()
	}
}

func (w *Worker) handle(ctx context.Context, j *mediajob.Job) {
	jctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	done := make(chan struct{})
	go w.heartbeat(jctx, cancel, j.ID, done)
	out, err := w.process(jctx, j)
	close(done)
	if cause := context.Cause(jctx); errors.Is(cause, mediajob.ErrLost) {
		out.rollback()
		w.Log.Info("задача прервана: отменена, исходник заменён или аренда перехвачена", "job", j.ID)
		return
	}
	fctx, fcancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer fcancel()
	if err != nil && ctx.Err() != nil {
		// Остановка воркера: задача возвращается в очередь сразу (попытка уже учтена).
		out.rollback()
		msg := "прервано остановкой воркера"
		_, rerr := db.New(w.DB).WorkerRetryLater(fctx, db.WorkerRetryLaterParams{ID: j.ID, Worker: txt(w.Name), Error: txt(msg)})
		w.Log.Info("задача возвращена в очередь при остановке", "job", j.ID, "err", rerr)
		return
	}
	if err == nil {
		err = w.succeed(fctx, j, out)
		if err == nil {
			if out.after != nil {
				out.after()
			}
			w.Log.Info("задача выполнена", "job", j.ID, "kind", j.Kind)
			return
		}
		out.rollback()
		if errors.Is(err, mediajob.ErrLost) {
			w.Log.Info("результат не записан: задача уже не наша", "job", j.ID)
			return
		}
	}
	retry, ferr := w.queue().Fail(fctx, j, err)
	w.Log.Warn("задача не выполнена", "job", j.ID, "kind", j.Kind, "attempt", j.Attempt, "retry", retry, "err", err, "record_err", ferr)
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

func (w *Worker) process(ctx context.Context, j *mediajob.Job) (outcome, error) {
	if j.Kind != "probe" && j.Kind != "hls" {
		return outcome{}, mediajob.Permanent{Msg: "неизвестный вид задачи"}
	}
	src, err := db.New(w.DB).WorkerGetSource(ctx, j.SourceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return outcome{}, mediajob.ErrLost
	}
	if err != nil {
		return outcome{}, err
	}
	path, err := w.Store.Path(src.StorageKey)
	if err != nil {
		return outcome{}, mediajob.Permanent{Msg: "неверный ключ исходника"}
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return outcome{}, mediajob.Permanent{Msg: "файл исходника не найден на диске"}
	case err != nil:
		return outcome{}, err
	case fi.Size() != src.SizeBytes:
		return outcome{}, mediajob.Permanent{Msg: "размер файла исходника не совпадает с записью"}
	}
	if j.Kind == "hls" {
		return w.processHLS(ctx, j, src, path)
	}
	check := w.Check
	if check == nil {
		check = w.Tools.Check
	}
	sum, err := check(ctx, path, src.Container)
	if err != nil {
		return outcome{}, err
	}
	b, err := json.Marshal(sum)
	if err != nil {
		return outcome{}, err
	}
	return outcome{apply: func(ctx context.Context, q *db.Queries) error {
		if _, err := q.WorkerSetProbe(ctx, db.WorkerSetProbeParams{ID: j.SourceID, Probe: b}); err != nil {
			return err
		}
		if w.HLS == nil {
			return nil
		}
		// Следующий шаг — HLS (ADR 0012); функция сама проверяет, что проверка succeeded,
		// поэтому статус задачи обновляется раньше в той же транзакции.
		_, err := q.WorkerEnqueueHLS(ctx, j.SourceID)
		return err
	}}, nil
}

// processHLS — нарезка в новый каталог; прежний удаляется только после фиксации нового ключа.
func (w *Worker) processHLS(ctx context.Context, j *mediajob.Job, src db.WorkerGetSourceRow, path string) (outcome, error) {
	if w.HLS == nil {
		return outcome{}, mediajob.Permanent{Msg: "каталог HLS не настроен"}
	}
	sum, err := w.Tools.Probe(ctx, path, src.Container)
	if err != nil {
		return outcome{}, err
	}
	w.HLS.CleanTemp()
	start := time.Now()
	res, err := w.HLS.Build(ctx, w.Tools, path, sum, max(w.Threads, 1))
	if err != nil {
		return outcome{}, err
	}
	w.Log.Info("HLS собран", "job", j.ID, "profiles", res.ProfileNames(), "bytes", res.Bytes, "took", time.Since(start).Round(time.Second))
	old := src.HlsKey.String
	return outcome{
		apply: func(ctx context.Context, q *db.Queries) error {
			n, err := q.WorkerSetHLS(ctx, db.WorkerSetHLSParams{ID: j.SourceID, HlsKey: txt(res.Key), Profiles: txt(res.ProfileNames()), Bytes: pgtype.Int8{Int64: res.Bytes, Valid: true}})
			if err == nil && n == 0 {
				err = mediajob.ErrLost
			}
			return err
		},
		after: func() {
			if old != "" && old != res.Key {
				if err := w.HLS.Remove(old); err != nil {
					w.Log.Warn("прежний HLS не удалён", "job", j.ID, "err", err)
				}
			}
		},
		undo: func() { _ = w.HLS.Remove(res.Key) },
	}, nil
}

// succeed — завершение (с проверкой, что задача наша) и результат одной транзакцией.
func (w *Worker) succeed(ctx context.Context, j *mediajob.Job, out outcome) error {
	tx, err := w.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	q := db.New(tx)
	if err := (mediajob.Queue{Q: q, Worker: w.Name}).Succeed(ctx, j.ID); err != nil {
		return err
	}
	if out.apply != nil {
		if err := out.apply(ctx, q); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func txt(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
