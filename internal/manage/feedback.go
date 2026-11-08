package manage

import (
	"context"

	"goanime/internal/db"
	"goanime/internal/feedback"
)

// Обратная связь в админке (ADR 0019): очередь, карточка, состояние и внутренняя заметка.
// Каждое изменение — в журнал той же транзакцией; текст обращения и адрес в журнал не пишутся.

// FeedbackPageSize — размер страницы очереди.
const FeedbackPageSize = 50

// ListFeedback — очередь обращений, новые сверху. category и state — из allowlist (” — все),
// иное значение трактуется как «все»; before — id последней строки предыдущей страницы.
func (s Service) ListFeedback(ctx context.Context, category, state string, before int64) ([]db.AdminListFeedbackRow, error) {
	if !in(category, feedback.Categories) {
		category = ""
	}
	if !in(state, feedback.States) {
		state = ""
	}
	if before < 0 {
		before = 0
	}
	return db.New(s.DB).AdminListFeedback(ctx, db.AdminListFeedbackParams{Category: category, State: state, Before: before, Lim: FeedbackPageSize})
}

// Feedback — карточка обращения.
func (s Service) Feedback(ctx context.Context, id int64) (db.AdminGetFeedbackRow, error) {
	r, err := db.New(s.DB).AdminGetFeedback(ctx, id)
	return r, mapErr(err)
}

// SetFeedbackState переводит обращение в open/closed/spam.
func (s Service) SetFeedbackState(ctx context.Context, a Actor, id int64, state string) error {
	if !in(state, feedback.States) {
		return Invalid{"state": "Неизвестное состояние."}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		f, err := q.AdminGetFeedback(ctx, id)
		if err != nil {
			return err
		}
		n, err := q.AdminSetFeedbackState(ctx, db.AdminSetFeedbackStateParams{State: state, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, "feedback.state", "feedback", id, map[string]any{"ref": f.Ref, "from": f.State, "to": state})
	})
}

// SetFeedbackNote сохраняет внутреннюю заметку (видна только в админке).
func (s Service) SetFeedbackNote(ctx context.Context, a Actor, id int64, note string) error {
	n, ok := clean(note, true)
	if !ok || runes(n) > feedback.NoteMax {
		return Invalid{"note": "Заметка: до 2000 символов."}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		f, err := q.AdminGetFeedback(ctx, id)
		if err != nil {
			return err
		}
		if f.Note == n {
			return ErrNoChange
		}
		if _, err := q.AdminSetFeedbackNote(ctx, db.AdminSetFeedbackNoteParams{Note: n, ID: id}); err != nil {
			return err
		}
		return audit(ctx, q, a, "feedback.note", "feedback", id, map[string]any{"ref": f.Ref, "chars": runes(n)})
	})
}
