package manage

// Персонал админки (ADR 0027): список учёток и создание модераторов Admin-ом из интерфейса.
// Роль 'moderator' задаёт функция БД admin_create_moderator (SECURITY DEFINER): рантайм не может
// создать учётку admin и не получает INSERT на admin_users. Пароль генерируется здесь и показывается один раз.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
)

// ErrForbidden — автор не действующий Admin (проверяет и функция БД).
var ErrForbidden = errors.New("manage: недостаточно прав")

// StaffMember — строка списка персонала (без хешей и секретов).
type StaffMember struct {
	ID       int64
	Username string
	Role     string
	Disabled bool
	Created  time.Time
	TOTP     bool
	Passkeys int
}

// Staff — учётки персонала (до 200).
func (s Service) Staff(ctx context.Context) ([]StaffMember, error) {
	rows, err := db.New(s.DB).ListStaff(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]StaffMember, 0, len(rows))
	for _, r := range rows {
		out = append(out, StaffMember{ID: r.ID, Username: r.Username, Role: r.Role, Disabled: r.Disabled, Created: r.CreatedAt.Time, TOTP: r.Totp, Passkeys: int(r.Passkeys)})
	}
	return out, nil
}

// newStaffPassword — 18 случайных байт (144 бита) в base64url: 24 символа.
func newStaffPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// CreateModerator создаёт учётку moderator и запись журнала staff.create_moderator в одной транзакции.
// Возвращает начальный пароль (показать один раз; в журнал и лог не попадает). Имя занято — ErrConflict;
// неверное имя — Invalid; автор не Admin — ErrForbidden.
func (s Service) CreateModerator(ctx context.Context, a Actor, username string) (int64, string, error) {
	name, ok := auth.NormalizeUsername(username)
	if !ok {
		return 0, "", Invalid{"username": "Имя: 3–32 символа a-z 0-9 . _ -, начинается с буквы или цифры."}
	}
	pw, err := newStaffPassword()
	if err != nil {
		return 0, "", err
	}
	h, err := auth.HashPassword(pw)
	if err != nil {
		return 0, "", err
	}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		var err error
		id, err = q.CreateModerator(ctx, db.CreateModeratorParams{ActorID: a.ID, Username: name, PasswordHash: h})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, a, "staff.create_moderator", "admin_user", id, map[string]any{"username": name, "role": auth.RoleModerator})
	})
	if err != nil {
		return 0, "", err
	}
	return id, pw, nil
}
