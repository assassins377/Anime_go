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
	// OAuth — кнопки входа через провайдеров с ключами (флаг oauth_login, ADR 0090).
	OAuth []OAuthButton
}

// OAuthButton — кнопка провайдера: ID — часть пути, Label — название.
type OAuthButton struct {
	ID    string
	Label string
}

// OAuthLinked — привязанный провайдер на странице аккаунта.
type OAuthLinked struct {
	ID    string
	Label string
	Email string
	Since string
}

// OAuthComplete — согласие 18+ перед созданием аккаунта через провайдера (ADR 0090).
type OAuthComplete struct {
	CSRF     string
	Invalid  bool
	Error    string
	Provider string
	Email    string
	Verified bool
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
	Follows             []AccountFollow
	UnreadNotifications int
	NotifyOptedOut      bool
	// Поля публичного профиля (ADR 0054); заполняются только при флаге public_profiles.
	ProfilePublic bool
	PublicID      string
	Bio           string
	AvatarURL     string
	AvatarInitial string
	ProfileError  string
	// AvatarPending — новый аватар на проверке; AvatarRejectReason — причина отклонения (ADR 0076).
	AvatarPremod       bool // флаг avatar_premoderation: подсказка «появится после проверки»
	AvatarPending      bool
	AvatarRejectReason string
	FavoritesPublic    bool
	WatchlistPublic    bool
	// Вход через провайдеров (флаг oauth_login, ADR 0090). NoPassword — аккаунт без пароля:
	// повторное подтверждение — свежий вход через провайдера, формы без поля пароля.
	OAuthOn        bool
	OAuthLinked    []OAuthLinked
	OAuthAvailable []OAuthButton
	NoPassword     bool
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
	// ActionPasskey — подтверждение блокировки ключом, без кода TOTP (ADR 0064).
	ActionPasskey bool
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

// PublicProfile — публичная страница /u/{код} (ADR 0054).
type PublicProfile struct {
	Name          string
	Initial       string
	Bio           string
	AvatarURL     string
	Since         string
	ShowFavorites bool
	Favorites     []Card
	FavoritesNext string
	ShowWatchlist bool
	Watchlist     []Card
	WatchlistNext string
	Mute          ProfileMute // кнопка mute (ADR 0094), Show=false — не показывать
}

// ProfileMute — кнопка «Скрывать комментарии» / «Снять скрытие» на публичном профиле (ADR 0094).
type ProfileMute struct {
	Show   bool
	Muted  bool
	Code   string
	CSRF   string
	Notice string
	Error  string
}

// MutedUser — строка списка /account/mutes (только публичные поля, без почты).
type MutedUser struct {
	UserID    int64
	Name      string
	Initial   string
	AvatarURL string
	Profile   string // /u/{код}, если профиль открыт
	Since     string
}

// AccountMutes — страница /account/mutes.
type AccountMutes struct {
	CSRF    string
	Notice  string
	Error   string
	Items   []MutedUser
	Total   int64
	Page    int
	HasPrev bool
	HasNext bool
}

// AccountFavorites — страница «Избранное» в аккаунте (ADR 0056).
type AccountFavorites struct {
	CSRF            string
	Notice          string
	Items           []Card
	NextURL         string
	FavoritesPublic bool
	CanPublish      bool // флаг public_profiles: показать переключатель приватности
}

// AccountWatchlist — страница «Буду смотреть» в аккаунте (ADR 0080).
type AccountWatchlist struct {
	CSRF            string
	Notice          string
	Items           []Card
	NextURL         string
	WatchlistPublic bool
	CanPublish      bool
}

// AdminProfiles — модерация публичных профилей (без почты).
type AdminProfiles struct {
	Bar    AdminBar
	Notice string
	Error  string
	Items  []AdminProfile
}

// AdminAvatars — очередь премодерации аватаров (ADR 0076), без почты.
type AdminAvatars struct {
	Bar    AdminBar
	Notice string
	Error  string
	Items  []AdminAvatar
}

// AdminAvatar — заявка на аватар: ImageURL — маршрут персонала, не публичный.
type AdminAvatar struct {
	UserID      int64
	Nickname    string
	Key         string
	ImageURL    string
	Since       string
	HasApproved bool
}

// AdminProfile — строка списка профилей.
type AdminProfile struct {
	ID        int64
	PublicID  string
	Public    bool
	Nickname  string
	HasBio    bool
	HasAvatar bool
	Disabled  bool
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

// AccountDelete — страница подтверждения удаления аккаунта (ADR 0087).
type AccountDelete struct {
	CSRF  string
	Error string
	// Sanctioned — действует ограничение: формы нет, только объяснение (удаление по запросу).
	Sanctioned bool
	// Contact — адрес владельца для запросов (/privacy §8); пусто — не выводится.
	Contact string
	// NoPassword — аккаунт без пароля (ADR 0090): подтверждение — свежий вход через провайдера.
	NoPassword bool
}

type unreadNotificationsKey struct{}

// WithUnreadNotifications — число непрочитанных уведомлений для колокольчика в шапке (ADR 0092).
func WithUnreadNotifications(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, unreadNotificationsKey{}, n)
}

// UnreadNotifications — число непрочитанных уведомлений из контекста запроса.
func UnreadNotifications(ctx context.Context) int {
	n, _ := ctx.Value(unreadNotificationsKey{}).(int)
	if n < 0 {
		return 0
	}
	return n
}

// NotificationBadge — текст бейджа («1»..«99», «99+»); пусто при 0.
func NotificationBadge(n int) string {
	if n <= 0 {
		return ""
	}
	if n > 99 {
		return "99+"
	}
	return fmt.Sprintf("%d", n)
}

// NotificationItem — строка списка /account/notifications (ADR 0092).
type NotificationItem struct {
	ID            int64
	Kind          string
	AnimeSlug     string
	AnimeTitle    string
	EpisodeNumber int
	EpisodeTitle  string
	URL           string
	// Text — готовая подпись для ответов и решений модерации (ADR 0096); пусто для новой серии.
	Text    string
	Read    bool
	When    string
	WhenISO string
}

// AccountNotifications — страница /account/notifications (ADR 0092).
type AccountNotifications struct {
	CSRF    string
	Notice  string
	Unread  int
	Page    int
	HasPrev bool
	HasNext bool
	Items   []NotificationItem
}
