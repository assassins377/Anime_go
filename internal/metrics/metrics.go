// Package metrics — операционные метрики в текстовом формате Prometheus (ADR 0024).
//
// Метки только из закрытых множеств: шаблон маршрута Echo (не фактический путь),
// метод из короткого списка и класс статуса. Запрос, IP, cookie, идентификаторы
// пользователей и тексты ошибок в метки не попадают. Отдаются только отдельным
// обработчиком на loopback-адресе (APP_METRICS_ADDR), не через публичный сервер.
package metrics

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/labstack/echo/v5"
)

// Buckets — границы гистограммы длительности HTTP, секунды.
var Buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// OtherRoute — метка для запросов без зарегистрированного маршрута (404 сканеров и т. п.).
const OtherRoute = "other"

var methods = map[string]bool{http.MethodGet: true, http.MethodPost: true}

type key struct{ route, method, class string }

type hist struct {
	counts []uint64 // по Buckets, не накопительно
	sum    float64
	n      uint64
}

// PoolStat — срез состояния пула PostgreSQL.
type PoolStat struct {
	Total, Idle, Acquired, Max int32
	AcquireCount, EmptyAcquire int64
	AcquireSeconds             float64
	Canceled                   int64
}

// QueueStat — агрегаты очереди media_jobs.
type QueueStat struct {
	Queued, Processing, ExpiredLeases, FailedLastHour int64
	OldestReadySeconds                                float64
}

// NotifyStat — агрегаты очереди писем о сериях (ADR 0052).
type NotifyStat struct {
	Queued, Sending, Failed, FailedLastHour int64
	OldestReadySeconds                      float64
}

// Registry собирает метрики. Нулевое значение не используется — New.
type Registry struct {
	mu       sync.Mutex
	reqs     map[key]uint64
	lat      map[string]*hist // по маршруту
	inflight atomic.Int64
	started  time.Time

	routes atomic.Pointer[map[string]bool]

	// Источники на время scrape (nil — не публикуются).
	Pool       func() PoolStat
	Queue      func(ctx context.Context) (QueueStat, error)
	Notify     func(ctx context.Context) (NotifyStat, error)
	PendingOld func(ctx context.Context) (int64, error)         // заявки аватаров старше 7 суток (ADR 0079)
	Retention  func(ctx context.Context) (RetentionStat, error) // последний запуск retention-purge (ADR 0085)
	Disks      map[string]string                                // метка → каталог (фиксированный набор из конфига)
	Ready      func(ctx context.Context) bool
	// BackupFile — файл состояния scripts/backup.sh (APP_BACKUP_STATUS_FILE, ADR 0028); пусто — не публикуется.
	BackupFile string
}

// New создаёт реестр.
func New() *Registry {
	return &Registry{reqs: map[key]uint64{}, lat: map[string]*hist{}, started: time.Now()}
}

// SetRoutes фиксирует допустимые метки маршрутов (шаблоны e.Router().Routes()).
func (r *Registry) SetRoutes(e *echo.Echo) {
	m := map[string]bool{}
	for _, rt := range e.Router().Routes() {
		if strings.HasPrefix(rt.Path, "/") && !strings.Contains(rt.Path, "*") {
			m[rt.Path] = true
		}
	}
	m["/static/*"] = true
	r.routes.Store(&m)
}

// Route нормализует шаблон маршрута в метку.
func (r *Registry) Route(path string) string {
	if p := r.routes.Load(); p != nil && (*p)[path] {
		return path
	}
	if strings.HasPrefix(path, "/static") {
		return "/static/*"
	}
	return OtherRoute
}

// Middleware считает запросы. Ставится первым после Pre: видит ответы ageGate, Recover и 404.
func (r *Registry) Middleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r.inflight.Add(1)
		start := time.Now()
		err := next(c)
		if err != nil {
			c.Echo().HTTPErrorHandler(c, err) // статус выставляет HTTPErrorHandler; дальше ошибку не передаём
			err = nil
		}
		r.inflight.Add(-1)
		status := 0
		if resp, uerr := echo.UnwrapResponse(c.Response()); uerr == nil {
			status = resp.Status
		}
		r.Observe(c.Path(), c.Request().Method, status, time.Since(start))
		return err
	}
}

// Observe учитывает один запрос.
func (r *Registry) Observe(path, method string, status int, d time.Duration) {
	route := r.Route(path)
	if !methods[method] {
		method = "other"
	}
	class := "5xx"
	if status >= 100 && status < 600 {
		class = fmt.Sprintf("%dxx", status/100)
	}
	sec := d.Seconds()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reqs[key{route, method, class}]++
	h := r.lat[route]
	if h == nil {
		h = &hist{counts: make([]uint64, len(Buckets))}
		r.lat[route] = h
	}
	for i, b := range Buckets {
		if sec <= b {
			h.counts[i]++
			break
		}
	}
	h.sum += sec
	h.n++
}

// ServeHTTP отдаёт /metrics. Только GET/HEAD; прочие пути — 404.
func (r *Registry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("X-Content-Type-Options", "nosniff")
	if req.URL.Path != "/metrics" {
		http.NotFound(w, req)
		return
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	if req.Method == http.MethodHead {
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), 2*time.Second)
	defer cancel()
	r.Write(ctx, w)
}

// Write выводит все метрики.
func (r *Registry) Write(ctx context.Context, w io.Writer) {
	r.mu.Lock()
	keys := make([]key, 0, len(r.reqs))
	for k := range r.reqs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.route != b.route {
			return a.route < b.route
		}
		if a.method != b.method {
			return a.method < b.method
		}
		return a.class < b.class
	})
	fmt.Fprintln(w, "# HELP goanime_http_requests_total HTTP-запросы по шаблону маршрута, методу и классу статуса.")
	fmt.Fprintln(w, "# TYPE goanime_http_requests_total counter")
	for _, k := range keys {
		fmt.Fprintf(w, "goanime_http_requests_total{route=%q,method=%q,code=%q} %d\n", k.route, k.method, k.class, r.reqs[k])
	}
	routes := make([]string, 0, len(r.lat))
	for k := range r.lat {
		routes = append(routes, k)
	}
	sort.Strings(routes)
	fmt.Fprintln(w, "# HELP goanime_http_request_duration_seconds Длительность обработки HTTP-запроса.")
	fmt.Fprintln(w, "# TYPE goanime_http_request_duration_seconds histogram")
	for _, rt := range routes {
		h := r.lat[rt]
		var cum uint64
		for i, b := range Buckets {
			cum += h.counts[i]
			fmt.Fprintf(w, "goanime_http_request_duration_seconds_bucket{route=%q,le=%q} %d\n", rt, fmtFloat(b), cum)
		}
		fmt.Fprintf(w, "goanime_http_request_duration_seconds_bucket{route=%q,le=\"+Inf\"} %d\n", rt, h.n)
		fmt.Fprintf(w, "goanime_http_request_duration_seconds_sum{route=%q} %s\n", rt, fmtFloat(h.sum))
		fmt.Fprintf(w, "goanime_http_request_duration_seconds_count{route=%q} %d\n", rt, h.n)
	}
	r.mu.Unlock()

	gauge(w, "goanime_http_in_flight_requests", "Запросы в обработке.", float64(r.inflight.Load()))
	gauge(w, "goanime_process_start_time_seconds", "Время запуска процесса (unix).", float64(r.started.Unix()))
	if r.Ready != nil {
		v := 0.0
		if r.Ready(ctx) {
			v = 1
		}
		gauge(w, "goanime_ready", "1 — /readyz отдал бы 200 (БД отвечает).", v)
	}
	if r.Pool != nil {
		p := r.Pool()
		gauge(w, "goanime_db_pool_connections", "Открытые соединения пула.", float64(p.Total))
		gauge(w, "goanime_db_pool_idle_connections", "Свободные соединения пула.", float64(p.Idle))
		gauge(w, "goanime_db_pool_acquired_connections", "Занятые соединения пула.", float64(p.Acquired))
		gauge(w, "goanime_db_pool_max_connections", "Предел пула.", float64(p.Max))
		counter(w, "goanime_db_pool_acquire_total", "Получения соединения.", float64(p.AcquireCount))
		counter(w, "goanime_db_pool_empty_acquire_total", "Получения с ожиданием (пул был пуст).", float64(p.EmptyAcquire))
		counter(w, "goanime_db_pool_canceled_acquire_total", "Получения, отменённые контекстом.", float64(p.Canceled))
		counter(w, "goanime_db_pool_acquire_seconds_total", "Суммарное время ожидания соединения.", p.AcquireSeconds)
	}
	if r.Queue != nil {
		q, err := r.Queue(ctx)
		up := 1.0
		if err != nil {
			up = 0
			slog.Warn("metrics: статистика очереди недоступна") // без текста ошибки: может содержать детали подключения
		} else {
			gauge(w, "goanime_media_jobs_queued", "Задачи media-worker в очереди.", float64(q.Queued))
			gauge(w, "goanime_media_jobs_processing", "Задачи в обработке.", float64(q.Processing))
			gauge(w, "goanime_media_jobs_expired_leases", "Задачи в обработке с истёкшей арендой (воркер завис/упал).", float64(q.ExpiredLeases))
			gauge(w, "goanime_media_jobs_failed_last_hour", "Задачи, окончательно проваленные за последний час.", float64(q.FailedLastHour))
			gauge(w, "goanime_media_queue_oldest_ready_seconds", "Возраст самой старой готовой к запуску задачи (queue lag).", q.OldestReadySeconds)
		}
		gauge(w, "goanime_media_queue_stats_up", "1 — статистика очереди прочитана.", up)
	}
	if r.Notify != nil {
		q, err := r.Notify(ctx)
		up := 1.0
		if err != nil {
			up = 0
			slog.Warn("metrics: статистика рассылки недоступна") // без текста ошибки: может содержать детали подключения
		} else {
			gauge(w, "goanime_episode_notify_queued", "Письма о сериях в очереди.", float64(q.Queued))
			gauge(w, "goanime_episode_notify_sending", "Письма о сериях в отправке.", float64(q.Sending))
			gauge(w, "goanime_episode_notify_failed", "Письма о сериях, окончательно проваленные.", float64(q.Failed))
			gauge(w, "goanime_episode_notify_failed_last_hour", "Письма о сериях, окончательно проваленные за последний час.", float64(q.FailedLastHour))
			gauge(w, "goanime_episode_notify_oldest_ready_seconds", "Возраст самой старой готовой рассылки (queue lag).", q.OldestReadySeconds)
		}
		gauge(w, "goanime_episode_notify_stats_up", "1 — статистика рассылки прочитана.", up)
	}
	if r.PendingOld != nil {
		n, err := r.PendingOld(ctx)
		up := 1.0
		if err != nil {
			up = 0
			slog.Warn("metrics: статистика очереди аватаров недоступна") // без текста ошибки
		} else {
			gauge(w, "goanime_avatar_pending_old", "Заявки на премодерацию аватара старше 7 суток (очередь персонала).", float64(n))
		}
		gauge(w, "goanime_avatar_pending_old_up", "1 — статистика очереди аватаров прочитана.", up)
	}
	if r.Retention != nil {
		r.writeRetention(ctx, w)
	}
	if r.BackupFile != "" {
		r.writeBackup(w)
	}
	if len(r.Disks) > 0 {
		names := make([]string, 0, len(r.Disks))
		for k := range r.Disks {
			names = append(names, k)
		}
		sort.Strings(names)
		fmt.Fprintln(w, "# HELP goanime_disk_free_ratio Доля свободного места на ФС каталога.")
		fmt.Fprintln(w, "# TYPE goanime_disk_free_ratio gauge")
		for _, n := range names {
			var st syscall.Statfs_t
			if syscall.Statfs(r.Disks[n], &st) != nil || st.Blocks == 0 {
				continue
			}
			fmt.Fprintf(w, "goanime_disk_free_ratio{dir=%q} %s\n", n, fmtFloat(float64(st.Bavail)/float64(st.Blocks)))
		}
	}
}

func gauge(w io.Writer, name, help string, v float64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n%s %s\n", name, help, name, name, fmtFloat(v))
}

func counter(w io.Writer, name, help string, v float64) {
	fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n%s %s\n", name, help, name, name, fmtFloat(v))
}

func fmtFloat(v float64) string {
	if math.IsInf(v, 1) {
		return "+Inf"
	}
	return fmt.Sprintf("%g", v)
}

// RetentionStat — последняя запись журнала retention.purge (ADR 0085). Kinds — закрытый набор
// категорий (retention.Kinds), Deleted — счётчики в том же порядке. LastRun нулевой — запусков не было.
type RetentionStat struct {
	LastRun time.Time
	Kinds   []string
	Deleted []int64
	// WarningsFailed — письма-предупреждения о неактивности, не отправленные после всех попыток (ADR 0086).
	WarningsFailed int64
}

func (r *Registry) writeRetention(ctx context.Context, w io.Writer) {
	st, err := r.Retention(ctx)
	up := 1.0
	if err != nil || len(st.Kinds) != len(st.Deleted) {
		up = 0
		slog.Warn("metrics: статистика очистки по срокам недоступна") // без текста ошибки
	} else {
		ts := 0.0
		if !st.LastRun.IsZero() {
			ts = float64(st.LastRun.Unix())
		}
		gauge(w, "goanime_retention_last_run_timestamp_seconds", "Время последнего запуска очистки по срокам хранения (0 — не было).", ts)
		fmt.Fprintln(w, "# HELP goanime_retention_last_deleted Строк удалено (inactive_warnings — писем поставлено) последним запуском очистки по срокам, по категориям.")
		fmt.Fprintln(w, "# TYPE goanime_retention_last_deleted gauge")
		for i, k := range st.Kinds {
			fmt.Fprintf(w, "goanime_retention_last_deleted{kind=%q} %s\n", k, fmtFloat(float64(st.Deleted[i])))
		}
		gauge(w, "goanime_retention_inactive_warnings_failed", "Письма-предупреждения о неактивности, не отправленные после всех попыток (учётки не удаляются).", float64(st.WarningsFailed))
	}
	gauge(w, "goanime_retention_stats_up", "1 — статистика очистки по срокам прочитана.", up)
}
