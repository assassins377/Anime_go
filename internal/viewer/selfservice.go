package viewer

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
)

// Самостоятельная выгрузка данных и удаление аккаунта (ADR 0087).

var (
	// ErrSanctioned — действует санкция: самостоятельно удалить аккаунт нельзя (только по запросу).
	ErrSanctioned = errors.New("viewer: действует ограничение")
	// ErrExportLimit — выгрузка уже скачивалась в течение ExportWindow.
	ErrExportLimit = errors.New("viewer: выгрузка не чаще раза в час")
	// ErrConfirm — не введено слово подтверждения.
	ErrConfirm = errors.New("viewer: нет подтверждения")
)

const (
	// ExportLimit — не больше строк в каждом списке выгрузки (самые новые; в totals — сколько всего).
	ExportLimit = 5000
	// ExportWindow — не чаще одной выгрузки за это время.
	ExportWindow = time.Hour
	// ExportFormat — имя и версия формата файла.
	ExportFormat  = "hentaiplus-account-export"
	ExportVersion = 1
	// ExportJSONName / ExportAvatarName / ExportPendingName — файлы в архиве.
	ExportJSONName    = "data.json"
	ExportAvatarName  = "avatar.webp"
	ExportPendingName = "avatar-pending.webp"
	// ActorSelf — исполнитель в журнале для действий зрителя над своим аккаунтом (без адреса и IP).
	ActorSelf = "viewer:self"
)

// DeleteWords — слово подтверждения удаления (любой регистр): русское или английское.
var DeleteWords = []string{"удалить", "delete"}

// ConfirmWordOK — введено ли слово подтверждения.
func ConfirmWordOK(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, w := range DeleteWords {
		if s == w {
			return true
		}
	}
	return false
}

// Export — выгрузка: JSON и ключи файлов аватара (файлы читает вызывающий из хранилища).
type Export struct {
	JSON             []byte
	AvatarKey        string
	AvatarPendingKey string
	At               time.Time
}

// Deleted — результат самостоятельного удаления: ключи файлов аватара для немедленного удаления.
type Deleted struct {
	AvatarKey        string
	AvatarPendingKey string
}

// reauth — действующая сессия и текущий пароль; неверные попытки ограничены (как смена пароля).
func (s Service) reauth(ctx context.Context, tok, password string) (Session, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return Session{}, err
	}
	p := s.Policy.withDefaults()
	key := fmt.Sprintf("vreauth:%d", se.UserID)
	if n, err := s.reserve(ctx, key); err != nil {
		return Session{}, err
	} else if n > p.EmailLimit {
		return Session{}, ErrThrottled
	}
	u, err := db.New(s.DB).GetViewerByID(ctx, se.UserID)
	if err != nil {
		return Session{}, err
	}
	if !u.PasswordSet {
		// Аккаунт без пароля (вход через провайдера, ADR 0090): подтверждение — свежий вход, не старше FreshLogin.
		info, err := db.New(s.DB).GetViewerAuthInfo(ctx, auth.HashToken(tok))
		if err != nil {
			return Session{}, ErrNoSession
		}
		if s.now().Sub(info.SessionCreatedAt.Time) > FreshLogin {
			return Session{}, ErrReauthStale
		}
		_ = db.New(s.DB).ClearLoginFailures(ctx, key)
		return se, nil
	}
	if password == "" || len(password) > auth.MaxPasswordLen {
		_, _ = s.verify(password, dummy())
		return Session{}, ErrInvalid
	}
	if ok, err := s.verify(password, u.PasswordHash); err != nil || !ok {
		return Session{}, ErrInvalid
	}
	_ = db.New(s.DB).ClearLoginFailures(ctx, key)
	return se, nil
}

// ExportData — все личные данные зрителя одним снимком (REPEATABLE READ, время в UTC). Нужен текущий
// пароль; не чаще одного раза в ExportWindow (попытка с неверным паролем лимит не расходует).
// В журнал — только факт выгрузки (без адреса и IP).
func (s Service) ExportData(ctx context.Context, tok, password string) (Export, error) {
	se, err := s.reauth(ctx, tok, password)
	if err != nil {
		return Export{}, err
	}
	q := db.New(s.DB)
	n, err := q.ReserveLoginAttempt(ctx, db.ReserveLoginAttemptParams{Key: fmt.Sprintf("vexp:%d", se.UserID), WindowSecs: ExportWindow.Seconds()})
	if err != nil {
		return Export{}, fmt.Errorf("viewer: throttle: %w", err)
	}
	if n > 1 {
		return Export{}, ErrExportLimit
	}
	var row db.ExportViewerDataRow
	t, err := s.DB.Begin(ctx)
	if err != nil {
		return Export{}, err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if _, err := t.Exec(ctx, "SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ WRITE"); err != nil {
		return Export{}, err
	}
	if _, err := t.Exec(ctx, "SET LOCAL TimeZone = 'UTC'"); err != nil {
		return Export{}, err
	}
	qt := db.New(t)
	row, err = qt.ExportViewerData(ctx, db.ExportViewerDataParams{ViewerID: se.UserID, Lim: ExportLimit})
	if errors.Is(err, pgx.ErrNoRows) {
		return Export{}, ErrNoSession
	}
	if err != nil {
		return Export{}, fmt.Errorf("viewer: export: %w", err)
	}
	if err := audit(ctx, qt, Actor{Name: ActorSelf}, "viewer.data_export", se.UserID, map[string]any{"format": ExportVersion}); err != nil {
		return Export{}, err
	}
	if err := t.Commit(ctx); err != nil {
		return Export{}, err
	}
	at := s.now().UTC()
	doc := struct {
		Format      string          `json:"format"`
		Version     int             `json:"version"`
		GeneratedAt string          `json:"generated_at"`
		Site        string          `json:"site,omitempty"`
		Limit       int             `json:"list_limit"`
		Notes       []string        `json:"notes"`
		Data        json.RawMessage `json:"data"`
	}{
		Format: ExportFormat, Version: ExportVersion, GeneratedAt: at.Format(time.RFC3339), Site: s.BaseURL, Limit: ExportLimit,
		Notes: []string{
			"Все времена — UTC (ISO 8601). All times are UTC.",
			"Пароль хранится только в виде хеша и в выгрузку не входит; токены сессий и ссылок из писем тоже. Password hash and tokens are not included.",
			"Ключей доступа (passkeys) у аккаунтов зрителей нет. Viewer accounts have no passkeys.",
			"Файл аватара — avatar.webp (опубликованный) и avatar-pending.webp (на проверке), если есть.",
			"Каждый список — не больше list_limit самых новых записей; полное число — в totals.",
			"Персонал, другие зрители и служебные заметки модераторов в выгрузку не входят.",
		},
		Data: row.Data,
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return Export{}, err
	}
	return Export{JSON: b, AvatarKey: row.AvatarKey.String, AvatarPendingKey: row.AvatarPendingKey.String, At: at}, nil
}

// WriteExportZip — архив: data.json и файлы аватара (open nil или os.ErrNotExist — файла нет).
func WriteExportZip(w io.Writer, e Export, open func(key string, pending bool) (io.ReadCloser, error)) error {
	z := zip.NewWriter(w)
	add := func(name string, r io.Reader) error {
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.At})
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		return err
	}
	if err := add(ExportJSONName, bytes.NewReader(e.JSON)); err != nil {
		return err
	}
	for _, a := range []struct {
		key, name string
		pending   bool
	}{{e.AvatarKey, ExportAvatarName, false}, {e.AvatarPendingKey, ExportPendingName, true}} {
		if a.key == "" || open == nil {
			continue
		}
		rc, err := open(a.key, a.pending)
		if err != nil {
			continue // файла нет (удалён или ещё не записан) — архив без него
		}
		err = add(a.name, io.LimitReader(rc, 8<<20))
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return z.Close()
}

// DeleteSelf — удаление своего аккаунта: действующая сессия, текущий пароль и слово подтверждения.
// Удаляет общая функция БД (тот же каскад, что при удалении по запросу и неактивных, ADR 0087);
// при действующей санкции — ErrSanctioned. Запись журнала — в той же транзакции, без адреса и IP.
// После удаления — письмо-подтверждение на прежний адрес, если почта настроена.
func (s Service) DeleteSelf(ctx context.Context, tok, password, confirm string) (Deleted, error) {
	if !ConfirmWordOK(confirm) {
		if _, err := s.Session(ctx, tok); err != nil {
			return Deleted{}, err
		}
		return Deleted{}, ErrConfirm
	}
	se, err := s.reauth(ctx, tok, password)
	if err != nil {
		return Deleted{}, err
	}
	mctx := s.mailCtx(ctx, se.Email, se.UserID) // язык письма — до удаления (locale в учётке)
	var out Deleted
	err = s.tx(ctx, func(q *db.Queries) error {
		keys, err := q.GetViewerAvatarKeysForDelete(ctx, se.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNoSession
		}
		if err != nil {
			return err
		}
		st, err := q.DeleteViewerSelf(ctx, auth.HashToken(tok))
		if err != nil {
			return err
		}
		switch st {
		case "ok":
		case "sanctioned":
			return ErrSanctioned
		default: // no_session, disabled
			return ErrNoSession
		}
		out = Deleted{AvatarKey: keys.AvatarKey.String, AvatarPendingKey: keys.AvatarPendingKey.String}
		return audit(ctx, q, Actor{Name: ActorSelf}, "viewer.self_delete", se.UserID, nil)
	})
	if err != nil {
		return Deleted{}, err
	}
	s.send(mailMsg(mctx, se.Email, "mail.account_deleted.subject", "mail.account_deleted.body", s.BaseURL), "account_deleted")
	return out, nil
}

// HasActiveSanction — есть ли действующая санкция любого вида (страница подтверждения удаления).
func (s Service) HasActiveSanction(ctx context.Context, viewerID int64) (bool, error) {
	return db.New(s.DB).HasAnyActiveViewerSanction(ctx, viewerID)
}

// DeleteAccounts — удаление по запросу (bin/admin viewer-delete, роль-мигратор): та же функция БД.
func DeleteAccounts(ctx context.Context, q *db.Queries, ids []int64) (int64, error) {
	return q.DeleteViewerAccounts(ctx, ids)
}
