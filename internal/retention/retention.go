// Package retention — автоматические сроки хранения (ADR 0085): окончательное удаление мягко
// удалённых комментариев, разобранных жалоб, закрытых обращений и рассмотренных апелляций.
// Запускает bin/admin retention-purge из ночного обслуживания; удаление — пакетами, каждый пакет
// в своей транзакции, чтобы не держать блокировки и память на сервере с 1 vCPU.
package retention

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
)

// Kinds — закрытый набор категорий: порядок выполнения, ключи журнала и метка kind в метриках.
// inactive_accounts — удалено неактивных аккаунтов, inactive_warnings — поставлено писем-предупреждений (ADR 0086).
var Kinds = []string{"episode_comments", "article_comments", "comment_reports", "feedback_closed", "feedback_spam", "sanction_appeals", "read_notifications", "inactive_accounts", "inactive_warnings"}

// Policy — сроки в сутках и размер пакета.
type Policy struct {
	CommentDays      int // мягко удалённый комментарий → окончательное удаление
	ReportDays       int // разобранная жалоба на комментарий
	FeedbackDays     int // закрытое обращение (с ответами)
	FeedbackSpamDays int // обращение, помеченное спамом
	AppealDays       int // рассмотренная апелляция после окончания санкции
	NotificationDays int // прочитанное уведомление на сайте (ADR 0092)
	Batch            int // строк в одном DELETE

	InactiveDays        int // аккаунт зрителя без активности → удаление (ADR 0086)
	InactiveWarningDays int // письмо-предупреждение за столько суток; удаление — не раньше чем через столько после отправки
	InactiveWarnLimit   int // писем-предупреждений, поставленных за один запуск (частота рассылки)
}

// Defaults — значения по умолчанию; совпадают с .env.example, юнитом обслуживания и /privacy
// (internal/deploytest проверяет согласованность).
var Defaults = Policy{CommentDays: 30, ReportDays: 365, FeedbackDays: 365, FeedbackSpamDays: 30, AppealDays: 365, NotificationDays: 90, Batch: 500,
	InactiveDays: 730, InactiveWarningDays: 30, InactiveWarnLimit: 100}

// maxBatches — предохранитель от бесконечного цикла: остаток доудалит следующая ночь.
const maxBatches = 2000

type envVar struct {
	name     string
	dst      *int
	min, max int
}

// FromEnv читает RETENTION_* (пусто — значение по умолчанию). Минимумы не дают опечаткой
// стереть свежие данные: комментарий и спам — не меньше 7 суток, остальное — не меньше 30.
func FromEnv(getenv func(string) string) (Policy, error) {
	p := Defaults
	vars := []envVar{
		{"RETENTION_COMMENT_DELETED_DAYS", &p.CommentDays, 7, 3650},
		{"RETENTION_COMMENT_REPORT_DAYS", &p.ReportDays, 30, 3650},
		{"RETENTION_FEEDBACK_DAYS", &p.FeedbackDays, 30, 3650},
		{"RETENTION_FEEDBACK_SPAM_DAYS", &p.FeedbackSpamDays, 7, 3650},
		{"RETENTION_APPEAL_DAYS", &p.AppealDays, 30, 3650},
		{"RETENTION_NOTIFICATION_READ_DAYS", &p.NotificationDays, 7, 3650},
		{"RETENTION_BATCH", &p.Batch, 10, 5000},
		{"RETENTION_INACTIVE_ACCOUNT_DAYS", &p.InactiveDays, 365, 3650},
		{"RETENTION_INACTIVE_WARNING_DAYS", &p.InactiveWarningDays, 7, 90},
		{"RETENTION_INACTIVE_WARN_LIMIT", &p.InactiveWarnLimit, 1, 1000},
	}
	for _, v := range vars {
		s := strings.TrimSpace(getenv(v.name))
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < v.min || n > v.max {
			return Policy{}, fmt.Errorf("%s: целое от %d до %d", v.name, v.min, v.max)
		}
		*v.dst = n
	}
	if p.InactiveWarningDays >= p.InactiveDays {
		return Policy{}, errors.New("RETENTION_INACTIVE_WARNING_DAYS должен быть меньше RETENTION_INACTIVE_ACCOUNT_DAYS")
	}
	return p, nil
}

// Beginner — *pgx.Conn и *pgxpool.Pool.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

type step struct {
	kind  string
	once  bool // один запрос за запуск (постановка писем: лимит — частота рассылки), а не пакеты до пустого
	del   func(q *db.Queries, ctx context.Context, p Policy) (int64, error)
	count func(q *db.Queries, ctx context.Context, p Policy) (int64, error)
}

func i32(n int) int32 { return int32(n) } //nolint:gosec // значения ограничены FromEnv

var steps = []step{
	{kind: "episode_comments",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteEpisodeComments(ctx, db.RetentionDeleteEpisodeCommentsParams{Days: i32(p.CommentDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountEpisodeComments(ctx, i32(p.CommentDays))
		}},
	{kind: "article_comments",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteArticleComments(ctx, db.RetentionDeleteArticleCommentsParams{Days: i32(p.CommentDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountArticleComments(ctx, i32(p.CommentDays))
		}},
	{kind: "comment_reports",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteReports(ctx, db.RetentionDeleteReportsParams{Days: i32(p.ReportDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountReports(ctx, i32(p.ReportDays))
		}},
	{kind: "feedback_closed",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteFeedbackClosed(ctx, db.RetentionDeleteFeedbackClosedParams{Days: i32(p.FeedbackDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountFeedbackClosed(ctx, i32(p.FeedbackDays))
		}},
	{kind: "feedback_spam",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteFeedbackSpam(ctx, db.RetentionDeleteFeedbackSpamParams{Days: i32(p.FeedbackSpamDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountFeedbackSpam(ctx, i32(p.FeedbackSpamDays))
		}},
	{kind: "sanction_appeals",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteAppeals(ctx, db.RetentionDeleteAppealsParams{Days: i32(p.AppealDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountAppeals(ctx, i32(p.AppealDays))
		}},
	{kind: "read_notifications",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteReadNotifications(ctx, db.RetentionDeleteReadNotificationsParams{Days: i32(p.NotificationDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountReadNotifications(ctx, i32(p.NotificationDays))
		}},
	// Сначала удаление (предупреждённые в прошлых циклах), затем постановка новых писем: учётка,
	// которой письмо ставится сегодня, сегодня удалена быть не может (warned_at ещё нет).
	{kind: "inactive_accounts",
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionDeleteInactiveViewers(ctx, db.RetentionDeleteInactiveViewersParams{
				Days: i32(p.InactiveDays), WarningDays: i32(p.InactiveWarningDays), Lim: i32(p.Batch)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionCountInactiveViewers(ctx, db.RetentionCountInactiveViewersParams{
				Days: i32(p.InactiveDays), WarningDays: i32(p.InactiveWarningDays)})
		}},
	{kind: "inactive_warnings", once: true,
		del: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			return q.RetentionEnqueueInactiveWarnings(ctx, db.RetentionEnqueueInactiveWarningsParams{
				WarningDays: i32(p.InactiveWarningDays), WarnAfterDays: i32(p.InactiveDays - p.InactiveWarningDays), Lim: i32(p.InactiveWarnLimit)})
		},
		count: func(q *db.Queries, ctx context.Context, p Policy) (int64, error) {
			n, err := q.RetentionCountInactiveWarnings(ctx, i32(p.InactiveDays-p.InactiveWarningDays))
			return min(n, int64(p.InactiveWarnLimit)), err
		}},
}

// Result — удалено (или, при dryRun, подлежит удалению) по категориям Kinds.
type Result map[string]int64

// Total — сумма удалённых строк (поставленные письма inactive_warnings не удаление и не входят).
func (r Result) Total() int64 {
	var t int64
	for k, n := range r {
		if k != "inactive_warnings" {
			t += n
		}
	}
	return t
}

// String — «episode_comments=0 article_comments=0 …» в порядке Kinds, для строки журнала.
func (r Result) String() string {
	parts := make([]string, 0, len(Kinds))
	for _, k := range Kinds {
		parts = append(parts, fmt.Sprintf("%s=%d", k, r[k]))
	}
	return strings.Join(parts, " ")
}

// Run удаляет пакетами до пустого пакета: ответы удаляются раньше родителя, поэтому родитель,
// чьи ответы ушли в этом же запуске, удаляется следующими пакетами. dryRun только считает
// кандидатов первого прохода (родители с ответами в счёт не входят).
func Run(ctx context.Context, conn Beginner, p Policy, dryRun bool) (Result, error) {
	if p.Batch <= 0 {
		return nil, errors.New("retention: размер пакета должен быть > 0")
	}
	res := Result{}
	for _, s := range steps {
		if dryRun {
			var n int64
			err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = s.count(q, ctx, p); return err })
			if err != nil {
				return res, fmt.Errorf("%s: %w", s.kind, err)
			}
			res[s.kind] = n
			continue
		}
		if s.once {
			var n int64
			err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = s.del(q, ctx, p); return err })
			if err != nil {
				return res, fmt.Errorf("%s: %w", s.kind, err)
			}
			res[s.kind] = n
			continue
		}
		for i := 0; i < maxBatches; i++ {
			var n int64
			err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = s.del(q, ctx, p); return err })
			if err != nil {
				return res, fmt.Errorf("%s: %w", s.kind, err)
			}
			res[s.kind] += n
			if n == 0 {
				break
			}
		}
	}
	return res, nil
}

func inTx(ctx context.Context, conn Beginner, f func(*db.Queries) error) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := f(db.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Details — тело записи журнала retention.purge: счётчики и действовавшие сроки.
// Метрики приложения читают из неё deleted (ParseDetails).
func Details(r Result, p Policy) map[string]any {
	del := map[string]int64{}
	for _, k := range Kinds {
		del[k] = r[k]
	}
	return map[string]any{
		"deleted": del,
		"days": map[string]int{
			"comment_deleted": p.CommentDays, "comment_report": p.ReportDays, "feedback": p.FeedbackDays,
			"feedback_spam": p.FeedbackSpamDays, "appeal": p.AppealDays,
			"inactive_account": p.InactiveDays, "inactive_warning": p.InactiveWarningDays,
		},
	}
}

// FailedWarnings — письма-предупреждения, не отправленные после всех попыток: такие учётки не
// удаляются (нет подтверждённой отправки), их видно в сводке, журнале и метрике.
func FailedWarnings(ctx context.Context, conn Beginner) (int64, error) {
	var n int64
	err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = q.CountFailedInactiveWarnings(ctx); return err })
	return n, err
}
