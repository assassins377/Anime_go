package migtest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/viewer"
)

const (
	avA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa1"
	avB = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa2"
	avC = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa3"
	avD = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa4"
	avE = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa5"
)

// TestAvatarPremoderationFlow — заявка, замена, одобрение, отклонение и удаление под рантайм-ролью (ADR 0076):
// публично виден только одобренный аватар, решения идут по ключу заявки, журнал без почты.
func TestAvatarPremoderationFlow(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	s := e.svc
	admin := viewer.Actor{ID: 0, Name: "cli:tester", IP: "127.0.0.1"}
	const email = "avatar-owner@example.com"
	if _, err := s.CreateInvite(ctx, admin, email); err != nil {
		t.Fatal(err)
	}
	tok, err := s.Register(ctx, e.mail.last(t, "invite"), "correct horse battery", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		t.Fatal(err)
	}
	uid := se.UserID
	if _, err := s.SetProfilePublic(ctx, tok, true); err != nil {
		t.Fatal(err)
	}
	pub := func() viewer.PublicProfile {
		t.Helper()
		ap, err := s.SessionProfile(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		p, err := s.PublicByCode(ctx, ap.PublicID)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	prof := func() viewer.AccountProfile {
		t.Helper()
		p, err := s.SessionProfile(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	// Без премодерации (флаг выключен) файл одобрен сразу.
	ch, err := s.SubmitAvatar(ctx, tok, avA, false)
	if err != nil || ch.Pending || ch.OldApproved != "" || ch.OldPending != "" {
		t.Fatalf("прямая публикация: %+v %v", ch, err)
	}
	if pub().AvatarKey != avA {
		t.Fatal("аватар не опубликован")
	}
	// Премодерация: публично остаётся прежний, у владельца — «на проверке».
	ch, err = s.SubmitAvatar(ctx, tok, avB, true)
	if err != nil || !ch.Pending || ch.OldPending != "" || ch.OldApproved != "" {
		t.Fatalf("заявка: %+v %v", ch, err)
	}
	if pub().AvatarKey != avA {
		t.Fatalf("публично виден не прежний аватар: %q", pub().AvatarKey)
	}
	if p := prof(); !p.AvatarPending || p.AvatarKey != avA || p.AvatarRejectReason != "" {
		t.Fatalf("профиль владельца: %+v", p)
	}
	// Замена заявки возвращает прежний ключ для удаления файла.
	ch, err = s.SubmitAvatar(ctx, tok, avC, true)
	if err != nil || ch.OldPending != avB {
		t.Fatalf("замена: %+v %v", ch, err)
	}
	q, err := s.PendingAvatars(ctx)
	if err != nil || len(q) != 1 || q[0].Key != avC || q[0].UserID != uid || !q[0].HasApproved {
		t.Fatalf("очередь: %+v %v", q, err)
	}
	// Устаревший ключ и чужой номер — ничего не меняют.
	if _, err := s.ApproveAvatar(ctx, admin, uid, avB); !errors.Is(err, viewer.ErrAvatarStale) {
		t.Fatalf("устаревший ключ: %v", err)
	}
	if _, err := s.ApproveAvatar(ctx, admin, uid+1000, avC); !errors.Is(err, viewer.ErrAvatarStale) {
		t.Fatalf("чужой номер: %v", err)
	}
	if err := s.RejectAvatar(ctx, admin, uid, avB, "не то"); !errors.Is(err, viewer.ErrAvatarStale) {
		t.Fatalf("отклонение устаревшего: %v", err)
	}
	if pub().AvatarKey != avA || !prof().AvatarPending {
		t.Fatal("неудачные решения изменили состояние")
	}
	// Одобрение: заявка становится аватаром, прежний возвращается для удаления файла.
	old, err := s.ApproveAvatar(ctx, viewer.Actor{ID: 0, Name: "cli:mod", IP: "127.0.0.1"}, uid, avC)
	if err != nil || old != avA {
		t.Fatalf("одобрение: %q %v", old, err)
	}
	if pub().AvatarKey != avC || prof().AvatarPending {
		t.Fatal("после одобрения")
	}
	if _, err := s.ApproveAvatar(ctx, admin, uid, avC); !errors.Is(err, viewer.ErrAvatarStale) {
		t.Fatalf("повторное одобрение: %v", err)
	}
	// Отклонение: причина нужна; одобренный аватар остаётся; владелец видит причину.
	if _, err := s.SubmitAvatar(ctx, tok, avD, true); err != nil {
		t.Fatal(err)
	}
	for _, why := range []string{"", "  ", "ab", strings.Repeat("я", 301), "плохо\x00"} {
		if err := s.RejectAvatar(ctx, admin, uid, avD, why); !errors.Is(err, viewer.ErrAvatarReason) {
			t.Fatalf("причина %q: %v", why, err)
		}
	}
	if !prof().AvatarPending {
		t.Fatal("отклонённая по форме причина сбросила заявку")
	}
	if err := s.RejectAvatar(ctx, viewer.Actor{ID: 0, Name: "cli:mod", IP: "127.0.0.1"}, uid, avD, "  Недопустимое   изображение "); err != nil {
		t.Fatal(err)
	}
	if p := prof(); p.AvatarPending || p.AvatarKey != avC || p.AvatarRejectReason != "Недопустимое изображение" {
		t.Fatalf("после отклонения: %+v", p)
	}
	if pub().AvatarKey != avC {
		t.Fatal("отклонение тронуло одобренный аватар")
	}
	if q, _ := s.PendingAvatars(ctx); len(q) != 0 {
		t.Fatalf("очередь не пуста: %+v", q)
	}
	// Журнал: ключ и причина, без почты.
	var n int
	if err := e.mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action IN ('viewer.avatar_approve','viewer.avatar_reject') AND object_type = 'viewer' AND object_id = $1`, uid).Scan(&n); err != nil || n != 2 {
		t.Fatalf("записей журнала: %d %v", n, err)
	}
	var leaked int
	if err := e.mig.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE action LIKE 'viewer.avatar_%' AND (details::text LIKE '%@%' OR ip = '' )`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("почта или пустой ip в журнале: %d %v", leaked, err)
	}
	var det string
	if err := e.mig.QueryRow(ctx, `SELECT details::text FROM admin_audit_log WHERE action = 'viewer.avatar_reject'`).Scan(&det); err != nil || !strings.Contains(det, avD) || !strings.Contains(det, "Недопустимое изображение") {
		t.Fatalf("журнал отклонения: %s %v", det, err)
	}
	// Закрытие сообщения; новая заявка тоже его сбрасывает.
	if err := s.DismissAvatarNotice(ctx, tok); err != nil || prof().AvatarRejectReason != "" {
		t.Fatalf("закрытие: %v", err)
	}
	if _, err := s.SubmitAvatar(ctx, tok, avE, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RejectAvatar(ctx, admin, uid, avE, "ещё раз"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitAvatar(ctx, tok, avB, true); err != nil || prof().AvatarRejectReason != "" {
		t.Fatalf("новая заявка не сбросила причину: %v", err)
	}
	// Заблокированный аккаунт: заявки нет в очереди и одобрить нельзя.
	if err := s.SetDisabled(ctx, admin, uid, true); err != nil {
		t.Fatal(err)
	}
	if q, _ := s.PendingAvatars(ctx); len(q) != 0 {
		t.Fatalf("заблокированный в очереди: %+v", q)
	}
	if _, err := s.ApproveAvatar(ctx, admin, uid, avB); !errors.Is(err, viewer.ErrAvatarStale) {
		t.Fatalf("одобрение заблокированному: %v", err)
	}
	if err := s.SetDisabled(ctx, admin, uid, false); err != nil {
		t.Fatal(err)
	}
	// Удаление убирает и аватар, и заявку.
	tok2, err := s.Login(ctx, email, "correct horse battery", "192.0.2.11")
	if err != nil {
		t.Fatal(err)
	}
	ch, err = s.RemoveAvatar(ctx, tok2)
	if err != nil || ch.OldApproved != avC || ch.OldPending != avB {
		t.Fatalf("удаление: %+v %v", ch, err)
	}
	if p, _ := s.SessionProfile(ctx, tok2); p.AvatarKey != "" || p.AvatarPending {
		t.Fatalf("после удаления: %+v", p)
	}
	// Кривой ключ отвергается до БД.
	if _, err := s.SubmitAvatar(ctx, tok2, "../x", true); !errors.Is(err, viewer.ErrNotFound) {
		t.Fatalf("плохой ключ: %v", err)
	}
	if _, err := s.SubmitAvatar(ctx, "bad", avA, true); !errors.Is(err, viewer.ErrNoSession) {
		t.Fatalf("без сессии: %v", err)
	}
}

// TestAvatarPremoderationConstraints — CHECK-ограничения 00043 и права рантайм-роли на новые столбцы.
func TestAvatarPremoderationConstraints(t *testing.T) {
	ctx := context.Background()
	e := newViewerEnv(t)
	if _, err := e.mig.Exec(ctx, `INSERT INTO viewer_users (email, password_hash) VALUES ('c@example.com', '$argon2id$x')`); err != nil {
		t.Fatal(err)
	}
	for name, sql := range map[string]string{
		"формат ключа":        `UPDATE viewer_users SET avatar_pending_key = 'ZZ', avatar_pending_at = now()`,
		"ключ без времени":    `UPDATE viewer_users SET avatar_pending_key = $1`,
		"время без ключа":     `UPDATE viewer_users SET avatar_pending_at = now()`,
		"причина без времени": `UPDATE viewer_users SET avatar_reject_reason = 'x'`,
		"время без причины":   `UPDATE viewer_users SET avatar_rejected_at = now()`,
		"пустая причина":      `UPDATE viewer_users SET avatar_reject_reason = '', avatar_rejected_at = now()`,
		"слишком длинная":     `UPDATE viewer_users SET avatar_reject_reason = repeat('я', 301), avatar_rejected_at = now()`,
		"ключ одобренного":    `UPDATE viewer_users SET avatar_key = 'bad'`,
	} {
		args := []any{}
		if strings.Contains(sql, "$1") {
			args = append(args, avA)
		}
		if _, err := e.mig.Exec(ctx, sql, args...); err == nil {
			t.Errorf("%s: ожидали отказ CHECK", name)
		}
	}
	if _, err := e.mig.Exec(ctx, `UPDATE viewer_users SET avatar_pending_key = $1, avatar_pending_at = now(), avatar_reject_reason = 'ok', avatar_rejected_at = now()`, avA); err != nil {
		t.Fatalf("корректная строка: %v", err)
	}
	// Рантайм-роль меняет только заявочные столбцы; почту и пароль — нет.
	if _, err := e.app.Exec(ctx, `UPDATE viewer_users SET avatar_pending_key = NULL, avatar_pending_at = NULL, avatar_reject_reason = NULL, avatar_rejected_at = NULL`); err != nil {
		t.Fatalf("UPDATE заявочных столбцов под %s: %v", appRole, err)
	}
	if _, err := e.app.Exec(ctx, `UPDATE viewer_users SET email = 'x@example.com'`); err == nil {
		t.Fatal("почта изменилась под рантайм-ролью")
	}
}

// TestAvatarPremoderationExistingAvatarsStayApproved — миграция 00043 оставляет существующие аватары одобренными:
// avatar_key не меняется и по-прежнему отдаётся публично, заявки нет; Down возвращает схему без потери avatar_key.
func TestAvatarPremoderationExistingAvatarsStayApproved(t *testing.T) {
	ctx := context.Background()
	url := tempDB(t)
	p, sqldb := provider(t, asRole(t, url, migratorRole))
	if _, err := p.UpTo(ctx, 42); err != nil {
		t.Fatal(err)
	}
	if _, err := sqldb.ExecContext(ctx, `INSERT INTO viewer_users (email, password_hash, public_id, profile_public, avatar_key) VALUES
		('old@example.com', '$argon2id$x', '`+strings.Repeat("c", 32)+`', true, '`+avA+`'),
		('none@example.com', '$argon2id$x', '`+strings.Repeat("d", 32)+`', true, NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 43); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	// Сверяем avatar_key сырым запросом: GetPublicProfile после 00044 читает и watchlist_public.
	var key43 string
	if err := pool.QueryRow(ctx, `SELECT avatar_key FROM viewer_users WHERE public_id = $1 AND profile_public AND NOT disabled`, strings.Repeat("c", 32)).Scan(&key43); err != nil || key43 != avA {
		t.Fatalf("существующий аватар не отдаётся публично: %q %v", key43, err)
	}
	var pend, withPending int
	if err := sqldb.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE avatar_pending_key IS NOT NULL OR avatar_reject_reason IS NOT NULL), count(*) FILTER (WHERE avatar_key IS NOT NULL) FROM viewer_users`).Scan(&pend, &withPending); err != nil || pend != 0 || withPending != 1 {
		t.Fatalf("после миграции: заявок %d, аватаров %d, %v", pend, withPending, err)
	}
	if _, err := p.DownTo(ctx, 42); err != nil {
		t.Fatal(err)
	}
	var key string
	if err := sqldb.QueryRowContext(ctx, `SELECT avatar_key FROM viewer_users WHERE email = 'old@example.com'`).Scan(&key); err != nil || key != avA {
		t.Fatalf("после Down: %q %v", key, err)
	}
	var cols int
	if err := sqldb.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_name = 'viewer_users' AND column_name LIKE 'avatar_%' AND column_name <> 'avatar_key'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("после Down остались столбцы: %d %v", cols, err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatalf("повторный Up: %v", err)
	}
}
