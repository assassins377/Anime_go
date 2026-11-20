package view

import (
	"context"
	"fmt"
)

// AccountForm — формы аккаунта зрителя: вход, регистрация, сброс (ADR 0014).
type AccountForm struct {
	CSRF   string
	Error  string
	Notice string
	Email  string // адрес (вход — введённый; регистрация — из приглашения, только показ)
	Next   string // куда вернуться после входа (локальный путь)
	// Invalid — ссылка недействительна: форма не показывается.
	Invalid bool
	// Open — открытая регистрация (email редактируемый); иначе — по приглашению.
	Open bool
	// OpenReg — на странице входа показать ссылку «Создать аккаунт».
	OpenReg bool
}

// AccountHome — страница аккаунта: адрес, смена пароля, выход.
type AccountHome struct {
	CSRF      string
	Email     string
	Nickname  string // сохранённый никнейм
	NickInput string // значение поля (после ошибки — введённое)
	NickError string
	Sessions  []AccountSession
	Notice    string
	Error     string
	Confirmed bool // false — баннер «подтвердите почту» и кнопка resend
	// RememberProgress / ShowContinue — настройки истории (ADR 0030); по умолчанию включены.
	RememberProgress bool
	ShowContinue     bool
	Sanctions        []SanctionNotice
	// Follows / NotifyOptedOut — список «Следить» и общий отказ от писем (ADR 0052).
	// Поля заполняются только при включённом флаге episode_notifications.
	Follows        []AccountFollow
	NotifyOptedOut bool
}

// AccountFollow — строка списка отслеживаемых тайтлов (ADR 0052).
type AccountFollow struct {
	Slug  string
	Title string
}

// AccountUnsubscribe — страница отписки по ссылке из письма (без входа, ADR 0052).
type AccountUnsubscribe struct {
	Invalid bool
	Done    bool
	Title   string // тайтл из письма; пусто — не предлагать отписку от тайтла
	Slug    string
	Token   string
}

// AccountSession — строка списка своих сеансов (L3, ADR 0016).
type AccountSession struct {
	ID       int64
	Device   string
	Created  string
	LastSeen string
	Current  bool
}

// AdminViewers — раздел «Зрители»: приглашения и аккаунты.
type AdminViewers struct {
	Bar    AdminBar
	Notice string
	Error  string
	Email  string // значение поля после ошибки
	// NewLink — ссылка только что созданного приглашения (показывается один раз, ответ не кэшируется).
	NewLink string
	NewSent bool
	MailOn  bool
	Invites []AdminInvite
	Viewers []AdminViewer
}

// AdminInvite — строка списка приглашений.
type AdminInvite struct {
	ID         int64
	Email      string
	Created    string
	Expires    string
	By         string
	StateLabel string
	CanRevoke  bool
}

// AdminViewer — строка списка зрителей.
type AdminViewer struct {
	ID        int64
	Email     string
	Nickname  string
	Created   string
	Disabled  bool
	Confirmed bool
	Sessions  int32
}

type viewerNameKey struct{}

// WithViewerName — имя вошедшего зрителя для шапки (ставит middleware только при auth_ui).
func WithViewerName(ctx context.Context, name string) context.Context {
	return context.WithValue(ctx, viewerNameKey{}, name)
}

// ViewerName — имя зрителя из контекста запроса; пусто — гость.
func ViewerName(ctx context.Context) string {
	n, _ := ctx.Value(viewerNameKey{}).(string)
	return n
}

type sanctionsKey struct{}

// WithSanctions — действующие ограничения зрителя для баннера в шаблоне (ставит middleware).
func WithSanctions(ctx context.Context, n []SanctionNotice) context.Context {
	return context.WithValue(ctx, sanctionsKey{}, n)
}

// Sanctions — действующие ограничения из контекста; nil — нет.
func Sanctions(ctx context.Context) []SanctionNotice {
	n, _ := ctx.Value(sanctionsKey{}).([]SanctionNotice)
	return n
}

// HistoryPage — /account/history (L3, ADR 0017).
type HistoryPage struct {
	CSRF   string
	Notice string
	Items  []HistoryItem
}

// HistoryItem — строка истории: серия, доля просмотренного, позиция, время (UTC).
type HistoryItem struct {
	URL     string
	Slug    string // для очистки прогресса тайтла
	Title   string
	Number  int
	Percent int
	At      string
	Done    bool
	When    string
}

// Clock — секунды как «м:сс» или «ч:мм:сс».
func Clock(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h, m, s := sec/3600, sec/60%60, sec%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}
