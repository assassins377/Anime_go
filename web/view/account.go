package view

// AccountForm — формы аккаунта зрителя: вход, регистрация, сброс (ADR 0014).
type AccountForm struct {
	CSRF   string
	Error  string
	Notice string
	Email  string // адрес (вход — введённый; регистрация — из приглашения, только показ)
	Next   string // куда вернуться после входа (локальный путь)
	// Invalid — ссылка недействительна: форма не показывается.
	Invalid bool
}

// AccountHome — страница аккаунта: адрес, смена пароля, выход.
type AccountHome struct {
	CSRF   string
	Email  string
	Notice string
	Error  string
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
	ID       int64
	Email    string
	Created  string
	Disabled bool
	Sessions int32
}
