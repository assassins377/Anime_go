package migtest

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"goanime/internal/feedback"
	"goanime/internal/manage"
)

// Обратная связь под ролью приложения (00020, ADR 0019): приём, лимит, номер, права, журнал.
func TestFeedbackAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, admin, who := m.ctx, m.app, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	fs := feedback.Service{DB: m.app.DB}
	in := feedback.Input{Category: "bug", Subject: "Плеер не открывает серию", Body: "После входа серия 1 показывает оболочку без потока.", Email: " R@Example.com "}

	var bad feedback.Invalid
	if _, err := fs.Submit(ctx, feedback.Input{Category: "admin", Subject: "x", Body: "y"}, 0, "192.0.2.1"); !errors.As(err, &bad) || len(bad) != 3 {
		t.Fatalf("неверная форма: %v %v", err, bad)
	}
	ref, err := fs.Submit(ctx, in, 0, "192.0.2.1")
	if err != nil || !regexp.MustCompile(`^FB-[0-9A-HJKMNP-TV-Z]{8}$`).MatchString(ref) {
		t.Fatalf("приём: %q %v", ref, err)
	}
	var email, state string
	var viewerNull bool
	var id int64
	if err := m.owner.QueryRow(ctx, `SELECT id, reply_email, state, viewer_id IS NULL FROM feedback_messages WHERE ref = $1`, ref).Scan(&id, &email, &state, &viewerNull); err != nil ||
		email != "r@example.com" || state != "open" || !viewerNull {
		t.Fatalf("сохранено: %q %q %v %v", email, state, viewerNull, err)
	}
	// Номера не порядковые и не повторяются.
	seen := map[string]bool{ref: true}
	for i := 0; i < 4; i++ {
		r, err := fs.Submit(ctx, in, 0, "192.0.2.1")
		if err != nil || seen[r] {
			t.Fatalf("отправка %d: %q %v", i, r, err)
		}
		seen[r] = true
	}
	// Лимит с адреса: 5 за окно, шестая — отказ; с другого адреса — проходит.
	if _, err := fs.Submit(ctx, in, 0, "192.0.2.1"); !errors.Is(err, feedback.ErrThrottled) {
		t.Fatalf("лимит: %v", err)
	}
	if _, err := fs.Submit(ctx, in, 0, "192.0.2.2"); err != nil {
		t.Fatalf("другой адрес: %v", err)
	}
	// Роль приложения не удаляет обращения и не правит текст, автора и номер.
	for _, q := range []string{
		`DELETE FROM feedback_messages`,
		`UPDATE feedback_messages SET body = 'x'`,
		`UPDATE feedback_messages SET reply_email = NULL`,
		`UPDATE feedback_messages SET viewer_id = 1`,
		`UPDATE feedback_messages SET ref = 'FB-00000000'`,
		`TRUNCATE feedback_messages`,
	} {
		if _, err := m.app.DB.Exec(ctx, q); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидался отказ, есть %v", q, err)
		}
	}
	// CHECK в БД — вторая линия: неверная категория не проходит и мимо сервиса.
	if _, err := m.app.DB.Exec(ctx, `INSERT INTO feedback_messages (ref, category, subject, body) VALUES ('FB-ZZZZZZZZ', 'admin', 'тема', 'достаточно длинный')`); err == nil {
		t.Fatal("CHECK category")
	}

	// Админка: очередь, фильтры, состояние и заметка с журналом той же транзакцией.
	rows, err := admin.ListFeedback(ctx, "bug", "open", 0)
	if err != nil || len(rows) != 6 || rows[0].ID < rows[1].ID {
		t.Fatalf("очередь: %d %v", len(rows), err)
	}
	if rows, _ := admin.ListFeedback(ctx, "question", "", 0); len(rows) != 0 {
		t.Fatal("фильтр категории")
	}
	if rows, _ := admin.ListFeedback(ctx, "'; DROP TABLE x; --", "zzz", 0); len(rows) != 6 {
		t.Fatal("неизвестный фильтр = все")
	}
	if _, err := admin.Feedback(ctx, 1<<40); !errors.Is(err, manage.ErrNotFound) {
		t.Fatalf("несуществующее: %v", err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "deleted"); !errors.As(err, new(manage.Invalid)) {
		t.Fatalf("неизвестное состояние: %v", err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "closed"); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetFeedbackState(ctx, who, id, "closed"); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повтор: %v", err)
	}
	if err := admin.SetFeedbackNote(ctx, who, id, "  Проверить на Safari  "); err != nil {
		t.Fatal(err)
	}
	if err := admin.SetFeedbackNote(ctx, who, id, strings.Repeat("я", 2001)); !errors.As(err, new(manage.Invalid)) {
		t.Fatalf("длинная заметка: %v", err)
	}
	f, err := admin.Feedback(ctx, id)
	if err != nil || f.State != "closed" || f.Note != "Проверить на Safari" || f.Ref != ref {
		t.Fatalf("карточка: %+v %v", f, err)
	}
	var n int
	var leaked bool
	if err := m.owner.QueryRow(ctx, `SELECT count(*), bool_or(details::text LIKE '%example.com%' OR details::text LIKE '%Safari%' OR details::text LIKE '%оболочку%')
		FROM admin_audit_log WHERE object_type = 'feedback' AND object_id = $1 AND action IN ('feedback.state', 'feedback.note')`, id).Scan(&n, &leaked); err != nil || n != 2 || leaked {
		t.Fatalf("журнал: %d leaked=%v %v", n, leaked, err)
	}
}
