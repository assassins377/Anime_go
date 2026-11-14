package auth

// Роли персонала и их права (ADR 0027, docs/spec/L3.md:15). Роль хранится в admin_users.role и
// меняется только под ролью-мигратором; новую учётку moderator создаёт функция admin_create_moderator.

const (
	// RoleAdmin — полный доступ к админке.
	RoleAdmin = "admin"
	// RoleModerator — всё, что Admin, кроме учёток зрителей, выключателей, подтверждения прав и персонала.
	RoleModerator = "moderator"
)

// Capability — право на группу действий админки.
type Capability string

const (
	// CapContent — каталог и эпизоды, таксономия, постеры, видео и задачи, запись/отклонение/отзыв прав,
	// журнал, обратная связь, свои ключи доступа.
	CapContent Capability = "content"
	// CapViewers — учётки зрителей: приглашения, блокировка, сессии.
	CapViewers Capability = "viewers"
	// CapRightsApprove — подтверждение прав (pending → approved и запись сразу в состоянии approved).
	CapRightsApprove Capability = "rights_approve"
	// CapKillSwitch — выключатели (APP_PLAYBACK, APP_PUBLICATION, MEDIA_*). В админке маршрутов нет:
	// переключаются только в окружении сервера; право зарезервировано, чтобы новый маршрут не открылся модератору.
	CapKillSwitch Capability = "kill_switch"
	// CapStaff — учётки персонала: создание модераторов.
	CapStaff Capability = "staff"
	// CapArticles — редакционные статьи и модерация комментариев к ним (только Admin, ADR 0034).
	CapArticles Capability = "articles"
)

// Can — разрешено ли роли действие. Неизвестная роль и неизвестное право — запрет (fail-closed).
func Can(role string, c Capability) bool {
	switch role {
	case RoleAdmin:
		switch c {
		case CapContent, CapViewers, CapRightsApprove, CapKillSwitch, CapStaff, CapArticles:
			return true
		}
	case RoleModerator:
		return c == CapContent
	}
	return false
}

// Auth methods — чем подтверждён второй фактор сессии (admin_sessions.auth_method).
const (
	MethodTOTP         = "totp"
	MethodRecovery     = "recovery"
	MethodPasskey      = "passkey"
	MethodTOTPFallback = "totp_fallback"
)
