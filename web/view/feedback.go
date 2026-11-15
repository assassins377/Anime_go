package view

// FeedbackForm — публичная форма обратной связи (L3, ADR 0019).
type FeedbackForm struct {
	CSRF       string
	Categories []Option
	Category   string
	Subject    string
	Body       string
	Email      string
	Errors     map[string]string
	Error      string // общая ошибка (лимит)
	// SignedIn — вошедший зритель: обращение связывается с аккаунтом.
	SignedIn bool
	// Ref — номер принятого обращения (страница «Отправлено»).
	Ref string
}

// AdminFeedback — очередь обращений.
type AdminFeedback struct {
	Bar        AdminBar
	Categories []Option
	States     []Option
	Category   string
	State      string
	Items      []AdminFeedbackRow
	Prev, Next string
}

// AdminFeedbackRow — строка очереди (без текста и контакта).
type AdminFeedbackRow struct {
	ID       int64
	Ref      string
	Subject  string
	Category string
	State    string
	Created  string
}

// AdminFeedbackItem — карточка обращения.
type AdminFeedbackItem struct {
	Bar       AdminBar
	Notice    string
	Error     string
	ID        int64
	Ref       string
	Category  string
	State     string
	StateCode string
	Subject   string
	Body      string
	Email     string // адрес для ответа, если указан
	Account   string // адрес аккаунта зрителя, если обращение от вошедшего
	Note      string
	NoteError string
	Created   string
	Updated   string
	// Ответ письмом (флаг feedback_replies, ADR 0050).
	RepliesOn  bool
	CanReply   bool
	ReplyOff   string // причина, почему ответить нельзя
	ReplyBody  string
	ReplyError string
	Replies    []AdminFeedbackReply
}

// AdminFeedbackReply — сохранённый ответ сотрудника.
type AdminFeedbackReply struct {
	Author  string
	Created string
	Body    string
}
