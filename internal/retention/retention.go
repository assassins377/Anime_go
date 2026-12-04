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
var Kinds = []string{"episode_comments", "article_comments", "comment_reports", "feedback_closed", "feedback_spam", "sanction_appeals"}

// Policy — сроки в сутках и размер пакета.
type Policy struct {
	CommentDays      int // мягко удалённый комментарий → окончательное удаление
	ReportDays       int // разобранная жалоба на комментарий
	FeedbackDays     int // закрытое обращение (с ответами)
	FeedbackSpamDays int // обращение, помеченное спамом
	AppealDays       int // рассмотренная апелляция после окончания санкции
	Batch            int // строк в одном DELETE
}

// Defaults — значения по умолчанию; совпадают с .env.example, юнитом обслуживания и /privacy
// (internal/deploytest проверяет согласованность).
var Defaults = Policy{CommentDays: 30, ReportDays: 365, FeedbackDays: 365, FeedbackSpamDays: 30, AppealDays: 365, Batch: 500}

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
		{"RETENTION_BATCH", &p.Batch, 10, 5000},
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
	return p, nil
}

// Beginner — *pgx.Conn и *pgxpool.Pool.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

type step struct {
	kind  string
	days  func(Policy) int
	del   func(ctx context.Context, q *db.Queries, days, lim int32) (int64, error)
	count func(q *db.Queries, ctx context.Context, days int32) (int64, error)
}

var steps = []step{
	{"episode_comments", func(p Policy) int { return p.CommentDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteEpisodeComments(ctx, db.RetentionDeleteEpisodeCommentsParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountEpisodeComments},
	{"article_comments", func(p Policy) int { return p.CommentDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteArticleComments(ctx, db.RetentionDeleteArticleCommentsParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountArticleComments},
	{"comment_reports", func(p Policy) int { return p.ReportDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteReports(ctx, db.RetentionDeleteReportsParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountReports},
	{"feedback_closed", func(p Policy) int { return p.FeedbackDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteFeedbackClosed(ctx, db.RetentionDeleteFeedbackClosedParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountFeedbackClosed},
	{"feedback_spam", func(p Policy) int { return p.FeedbackSpamDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteFeedbackSpam(ctx, db.RetentionDeleteFeedbackSpamParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountFeedbackSpam},
	{"sanction_appeals", func(p Policy) int { return p.AppealDays },
		func(ctx context.Context, q *db.Queries, d, l int32) (int64, error) {
			return q.RetentionDeleteAppeals(ctx, db.RetentionDeleteAppealsParams{Days: d, Lim: l})
		}, (*db.Queries).RetentionCountAppeals},
}

// Result — удалено (или, при dryRun, подлежит удалению) по категориям Kinds.
type Result map[string]int64

// Total — сумма по категориям.
func (r Result) Total() int64 {
	var t int64
	for _, n := range r {
		t += n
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
		days := int32(s.days(p))
		if dryRun {
			var n int64
			err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = s.count(q, ctx, days); return err })
			if err != nil {
				return res, fmt.Errorf("%s: %w", s.kind, err)
			}
			res[s.kind] = n
			continue
		}
		for i := 0; i < maxBatches; i++ {
			var n int64
			err := inTx(ctx, conn, func(q *db.Queries) (err error) { n, err = s.del(ctx, q, days, int32(p.Batch)); return err })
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
		},
	}
}
