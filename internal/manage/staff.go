package manage

// Персонал админки (ADR 0027): список учёток и создание модераторов Admin-ом из интерфейса.
// Роль 'moderator' задаёт функция БД admin_create_moderator (SECURITY DEFINER): рантайм не может
// создать учётку admin и не получает INSERT на admin_users. Пароль генерируется здесь и показывается один раз.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/mail"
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

// SetModeratorDisabled блокирует или разблокирует учётку moderator (не Admin и не себя).
// При блокировке все сессии отзываются. Журнал: staff.disable / staff.enable.
func (s Service) SetModeratorDisabled(ctx context.Context, a Actor, id int64, disabled bool) error {
	if id <= 0 || id == a.ID {
		return ErrForbidden
	}
	action := "staff.enable"
	if disabled {
		action = "staff.disable"
	}
	return s.tx(ctx, func(q *db.Queries) error {
		u, err := q.GetAdminUserForStaff(ctx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if u.Role != auth.RoleModerator {
			return ErrForbidden
		}
		if u.Disabled == disabled {
			return ErrNoChange
		}
		n, err := q.SetAdminDisabledByID(ctx, db.SetAdminDisabledByIDParams{ID: id, Disabled: disabled})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		if disabled {
			if _, err := q.RevokeAdminSessionsByID(ctx, id); err != nil {
				return err
			}
		}
		return audit(ctx, q, a, action, "admin_user", id, map[string]any{"username": u.Username, "disabled": disabled})
	})
}

// Ошибки смены роли администратора (ADR 0066).
var (
	ErrOwnRole    = errors.New("manage: нельзя изменить свою роль")
	ErrLastAdmin  = errors.New("manage: нельзя снять последнего действующего администратора")
	ErrDisabled   = errors.New("manage: нельзя назначить администратора заблокированной учётке")
	ErrMailOff    = errors.New("manage: отправка писем не настроена")
	ErrMailFailed = errors.New("manage: роль изменена, письмо не отправлено")
)

// SetStaffRole назначает или снимает роль администратора (только admin ↔ moderator).
// Сессии цели отзываются. После успеха — письмо на notify (без секретов и ссылок входа).
// Журнал: staff.grant_admin / staff.revoke_admin или *_denied (отказы пишутся в отдельной
// завершённой транзакции: журнал только дополняется и не откатывается вместе с ошибкой).
func (s Service) SetStaffRole(ctx context.Context, a Actor, id int64, role, notify string) error {
	grant := role == auth.RoleAdmin
	action := "staff.revoke_admin"
	denied := "staff.revoke_admin_denied"
	if grant {
		action = "staff.grant_admin"
		denied = "staff.grant_admin_denied"
	} else if role != auth.RoleModerator {
		return Invalid{"role": "Можно назначить только роль администратора или вернуть роль модератора."}
	}
	fail := func(reason string, err error) error {
		_ = s.tx(ctx, func(q *db.Queries) error {
			return audit(ctx, q, a, denied, "admin_user", id, map[string]any{"reason": reason, "role": role})
		})
		return err
	}
	if notify == "" {
		return fail("email", Invalid{"email": "Укажите адрес электронной почты, чтобы уведомить сотрудника."})
	}
	if s.Mail == nil {
		return fail("mail_off", ErrMailOff)
	}
	if id <= 0 || id == a.ID {
		return fail("self", ErrOwnRole)
	}
	var username, oldRole string
	err := s.tx(ctx, func(q *db.Queries) error {
		u, err := q.GetAdminUserForStaff(ctx, id)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errNotFound
			}
			return err
		}
		username, oldRole = u.Username, u.Role
		code, err := q.SetStaffRole(ctx, db.SetStaffRoleParams{ActorID: a.ID, ID: id, Role: role})
		if err != nil {
			return err
		}
		if code != "ok" {
			return roleCodeError(code)
		}
		return audit(ctx, q, a, action, "admin_user", id, map[string]any{"username": u.Username, "from": u.Role, "to": role})
	})
	if err != nil {
		if errors.Is(err, errNotFound) {
			return fail("not_found", ErrNotFound)
		}
		var rc roleCode
		if errors.As(err, &rc) {
			return fail(rc.reason, rc.err)
		}
		return err
	}
	subj := "Ваша роль в админке Hentaiplus изменена"
	body := "Здравствуйте.\n\nВам назначена роль администратора. Войдите в админку своим обычным способом.\n\nВ этом письме нет паролей, кодов и ссылок для входа.\n"
	if !grant {
		body = "Здравствуйте.\n\nРоль администратора с вас снята, назначена роль модератора. Войдите в админку своим обычным способом.\n\nВ этом письме нет паролей, кодов и ссылок для входа.\n"
	}
	if err := s.Mail.Send(ctx, mail.Message{To: notify, Subject: subj, Text: body}); err != nil {
		slog.Warn("staff role mail failed", "err", err)
		_ = s.tx(ctx, func(q *db.Queries) error {
			return audit(ctx, q, a, action+"_mail", "admin_user", id, map[string]any{"username": username, "from": oldRole, "to": role, "mailed": false})
		})
		return ErrMailFailed
	}
	return nil
}

type roleCode struct {
	reason string
	err    error
}

func (e roleCode) Error() string { return e.err.Error() }
func (e roleCode) Unwrap() error { return e.err }

var errNotFound = errors.New("manage: staff role target not found")

func roleCodeError(code string) error {
	switch code {
	case "self":
		return roleCode{"self", ErrOwnRole}
	case "last_admin":
		return roleCode{"last_admin", ErrLastAdmin}
	case "disabled":
		return roleCode{"disabled", ErrDisabled}
	case "no_change":
		return roleCode{"no_change", ErrNoChange}
	case "not_found":
		return roleCode{"not_found", ErrNotFound}
	case "forbidden", "invalid":
		return roleCode{code, ErrForbidden}
	default:
		return roleCode{"invalid", ErrForbidden}
	}
}
