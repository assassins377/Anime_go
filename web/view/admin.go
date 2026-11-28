package view

// Админка каталога (L2, этап 3, ADR 0007).

// AdminBar — шапка админки: пользователь и токен CSRF для форм страницы.
type AdminBar struct {
	Username  string
	CSRF      string
	Section   string // anime | media | audit — активный пункт меню
	MediaOn   bool   // пункт «Видео» (ADR 0011)
	ViewersOn bool   // пункт «Зрители» (ADR 0014)
	// FeedbackOn — пункт «Обратная связь» (ADR 0019).
	FeedbackOn bool
	// ArticlesOn — пункт «Статьи» (только Admin, ADR 0034).
	ArticlesOn bool
	// PasskeysOn — пункт «Ключи доступа» (ADR 0023).
	PasskeysOn bool
	// StaffOn — пункт «Персонал» (только Admin, ADR 0027); CanApproveRights — кнопка «Подтвердить права»
	// и состояние «подтверждено» в форме новой записи (только Admin); Moderator — роль сессии.
	StaffOn bool
	// RolesOn — пункт «Роли»: назначение и снятие администратора (только Admin, ADR 0066).
	RolesOn          bool
	CanApproveRights bool
	Moderator        bool
	// ModerationOn — жалобы, санкции, апелляции и комментарии (CapModeration, ADR 0036).
	ModerationOn bool
	// EpisodeCommentsOn — очередь комментариев к сериям.
	EpisodeCommentsOn bool
	// ArticlesCommentsOn — очередь комментариев к статьям (без редактора статей).
	ArticlesCommentsOn bool
	// ProfilesOn — модерация публичных профилей (CapModeration, флаг public_profiles, ADR 0054).
	ProfilesOn bool
	// AvatarsOn — очередь премодерации аватаров (CapModeration, флаги public_profiles и avatar_premoderation, ADR 0076).
	AvatarsOn bool
	// ViewStatsOn — пункт «Статистика» и блок на тайтле (ADR 0060).
	ViewStatsOn bool
}

// AdminPasskeys — /admin/passkeys: свои ключи доступа.
type AdminPasskeys struct {
	Bar    AdminBar
	Notice string
	Error  string
	Keys   []AdminPasskey
	Max    int
	// EnrollOnly — APP_ADMIN_PASSKEY_REQUIRED и ключей нет: первый ключ — по коду регистрации (форма скрыта);
	// KeepLast — единственный ключ не удаляется (ADR 0027).
	EnrollOnly bool
	KeepLast   bool
}

// AdminPasskey — строка списка ключей (без ключевого материала).
type AdminPasskey struct {
	ID       int64
	Name     string
	Synced   bool
	Created  string
	LastUsed string
}

// AdminAnimeRow — строка списка тайтлов.
type AdminAnimeRow struct {
	ID        int64
	Title     string
	Slug      string
	Kind      string
	Year      int
	Published bool
	Episodes  int
	Updated   string
}

// AdminAnimeList — /admin.
type AdminAnimeList struct {
	Bar    AdminBar
	Notice string
	Query  string
	Items  []AdminAnimeRow
	Total  int
	Page   int
	Prev   string // адрес предыдущей страницы ("" — нет)
	Next   string
}

// AdminEpisodeRow — эпизод в карточке тайтла.
type AdminEpisodeRow struct {
	ID        int64
	Number    int
	Title     string
	Published bool
}

// AdminAnimeForm — /admin/anime/new и /admin/anime/{id}.
type AdminAnimeForm struct {
	Bar AdminBar
	// DeletePasskey — удаление подтверждается ключом, а не кодом (модератор, ADR 0069).
	DeletePasskey bool
	Notice        string
	Error         string // общая ошибка (конфликт, неверный код подтверждения)
	ID            int64  // 0 — новый тайтл
	Slug          string
	Title         string
	TitleEn       string
	AltTitles     string // по одному в строке
	Synopsis      string
	SynopsisEn    string
	Kind          string
	Year          string
	AgeRating     string
	Release       string
	Errors        map[string]string
	Published     bool
	PublicURL     string // адрес на сайте (для опубликованного)
	Kinds         []Option
	Ratings       []Option
	Releases      []Option
	Episodes      []AdminEpisodeRow
	NewNumber     string // предлагаемый номер следующего эпизода
	EpErrors      map[string]string
	EpTitle       string
	EpTitleEn     string

	// Этап 4 (ADR 0008).
	PostersEnabled  bool
	PosterURL       string // "" — постера нет (на сайте заглушка)
	PosterMax       string // «5 МБ»
	Featured        string // позиция в «Подборке» ("" — нет); при флаге не используется
	FeaturedRetired bool   // флаг trending_auto: форма скрыта, позиции сохранены
	Genres          []Check
	Studios         []Check
	Relations       []AdminRelation
	RelKinds        []Option
	LinkErrors      map[string]string
	RelSlug         string

	// Views — блок просмотров на карточке тайтла (nil, если флаг выключен).
	Views *AdminViews

	// FramesOn — флаг title_frames и каталог загрузок (ADR 0073).
	FramesOn   bool
	FramesDemo bool // слаг demo-*: загрузка запрещена
	Frames     []AdminFrame
	FrameMax   string // «5 МБ»
	FramesPub  bool   // действующие права promo — кадры будут видны на сайте
}

// AdminFrame — кадр в редакторе тайтла.
type AdminFrame struct {
	ID       int64
	Position int
	URL      string
	ThumbURL string
	Alt      string
}

// Check — флажок (жанр/студия тайтла).
type Check struct {
	ID      int64
	Name    string
	Checked bool
}

// AdminRelation — связь тайтла.
type AdminRelation struct {
	RelatedID int64
	Title     string
	Kind      string
	Published bool
}

// AdminTerm — жанр или студия в списке.
type AdminTerm struct {
	ID     int64
	Slug   string
	Name   string
	NameEn string
	Uses   int
}

// AdminTerms — /admin/genres и /admin/studios.
type AdminTerms struct {
	Bar    AdminBar
	Notice string
	Error  string
	Base   string // /admin/genres | /admin/studios
	Title  string // «Жанры» | «Студии»
	Items  []AdminTerm
	Errors map[string]string
	Slug   string
	Name   string
	NameEn string
	EditID int64 // строка с ошибкой переименования
}

// AdminEpisodeForm — /admin/episodes/{id}.
type AdminEpisodeForm struct {
	Bar AdminBar
	// DeletePasskey — удаление подтверждается ключом, а не кодом (модератор, ADR 0069).
	DeletePasskey bool
	Notice        string
	Error         string
	ID            int64
	AnimeID       int64
	AnimeTitle    string
	Number        string
	Title         string
	TitleEn       string
	Errors        map[string]string
	Published     bool
	// Source — исходное видео (ADR 0011); MediaOn=false — блок не показывается.
	MediaOn bool
	Source  AdminSource
}

// AdminSource — исходное видео эпизода и последняя задача проверки.
type AdminSource struct {
	Present    bool
	Size       string
	Container  string
	Uploaded   string
	HLS        string // готовый HLS: профили и объём; пусто — нет
	HLSAt      string
	JobKind    string // вид последней задачи
	JobID      int64
	State      string // queued|processing|succeeded|failed|cancelled
	StateLabel string
	Attempts   string
	Error      string
	Summary    string
	CanRetry   bool
	CanCancel  bool
	Command    string // команда загрузки/замены на сервере
}

// AdminMediaJob — строка списка задач.
type AdminMediaJob struct {
	ID         int64
	KindLabel  string
	State      string
	StateLabel string
	Attempts   string
	Error      string
	Updated    string
	Episode    string
	EpisodeURL string
	CanRetry   bool
	CanCancel  bool
	From       string // list | failed — куда вернуться после действия
}

// AdminMedia — страница задач media-worker; Failed — раздел «Ошибки обработки».
type AdminMedia struct {
	Bar    AdminBar
	Failed bool
	Notice string
	Error  string
	Items  []AdminMediaJob
}

// AdminAuditRow — запись журнала.
type AdminAuditRow struct {
	At      string
	Actor   string
	Action  string
	Object  string
	Link    string // ссылка на объект в админке ("" — нет)
	IP      string
	Details string
}

// AdminAudit — /admin/audit.
type AdminAudit struct {
	Bar   AdminBar
	Items []AdminAuditRow
	Next  string
}

// AdminRights — права на материал тайтла (ADR 0015).
type AdminRights struct {
	Bar        AdminBar
	Notice     string
	Error      string
	AnimeID    int64
	AnimeTitle string
	Items      []AdminRightsRow
	// Форма новой записи.
	Bases  []Option
	States []Option
	Form   AdminRightsForm
	Errors map[string]string
}

// AdminRightsForm — значения формы новой записи прав.
type AdminRightsForm struct {
	Episode, Basis, Holder, ContractRef, Territories, ValidFrom, ValidUntil, State, Note string
	Uses                                                                                 map[string]bool
}

// AdminRightsRow — запись прав в списке.
type AdminRightsRow struct {
	ID          int64
	Scope       string // «весь тайтл» или «эпизод N»
	Basis       string
	Holder      string
	ContractRef string
	Territories string
	Uses        string
	Period      string
	StateLabel  string
	Active      bool // действует сейчас
	Note        string
	Reason      string
	CanApprove  bool
	CanRevoke   bool
}

// AdminStaff — /admin/staff: учётки персонала и создание модератора (ADR 0027).
type AdminStaff struct {
	Bar      AdminBar
	Notice   string
	Error    string
	Username string // введённое имя (при ошибке)
	Items    []AdminStaffRow
	// NewUser, NewPassword — созданная учётка и начальный пароль: показываются один раз.
	NewUser     string
	NewPassword string
	// ActionPasskey — подтверждение блокировки ключом, без кода TOTP (ADR 0064).
	ActionPasskey bool
}

// AdminStaffRow — строка списка персонала.
type AdminStaffRow struct {
	ID       int64
	Username string
	Role     string
	RoleKey  string // auth.Role* — чтобы шаблон отличил модератора
	Self     bool
	Disabled bool
	Created  string
	TOTP     bool
	Passkeys int
}

// AdminStaffRoles — /admin/staff/roles: назначение и снятие роли администратора (ADR 0066).
type AdminStaffRoles struct {
	Bar    AdminBar
	Notice string
	Error  string
	Email  string // адрес уведомления, если форма не принята
	Items  []AdminStaffRoleRow
}

// AdminStaffRoleRow — строка на странице ролей.
type AdminStaffRoleRow struct {
	ID        int64
	Username  string
	Role      string
	RoleKey   string
	Self      bool
	Disabled  bool
	LastAdmin bool // единственный действующий admin: снять нельзя
	CanGrant  bool // действующий модератор, не вы
	CanRevoke bool // admin, не вы, и не последний действующий
}

// AdminComments — очередь комментариев к сериям (/admin/episode-comments).
type AdminComments struct {
	Bar    AdminBar
	Filter string
	Notice string
	Error  string
	Items  []AdminCommentRow
	Prev   string // адрес предыдущей страницы ("" — нет)
	Next   string
}

// AdminCommentRow — строка очереди комментариев (статья или серия).
type AdminCommentRow struct {
	ID, ParentID int64
	Author       string
	Body         string
	Date         string
	Hidden       bool
	Deleted      bool
	URL          string
	Title        string
}

// AdminReports — очередь жалоб.
type AdminReports struct {
	Bar    AdminBar
	Status string
	Notice string
	Error  string
	Items  []AdminReportRow
	Prev   string
	Next   string
}

// AdminReportRow — строка жалобы.
type AdminReportRow struct {
	ID, TargetID, ReporterID, AuthorID int64
	Kind, KindLabel                    string
	Reason, ReasonLabel                string
	Details                            string
	Status                             string
	Author, Reporter                   string
	TargetURL, TargetTitle             string
	At, Handled, Handler, Note         string
}

// AdminReport — карточка жалобы.
type AdminReport struct {
	Bar   AdminBar
	Item  AdminReportRow
	Body  string
	Error string
	Note  string
}

// AdminSanctions — список санкций.
type AdminSanctions struct {
	Bar      AdminBar
	ViewerID int64
	Active   bool
	Notice   string
	Error    string
	Items    []AdminSanctionRow
	Prev     string
	Next     string
}

// AdminSanctionRow — строка санкции.
type AdminSanctionRow struct {
	ID, ViewerID                      int64
	Nickname, Kind, KindLabel, Reason string
	Issuer, Starts, Ends              string
	Active, Permanent                 bool
	Revoked                           bool
}

// AdminSanctionForm — вынести или просмотреть санкцию.
type AdminSanctionForm struct {
	Bar       AdminBar
	ViewerID  int64
	Nickname  string
	Kind      string
	Reason    string
	Days      string
	Permanent bool
	NeedCode  bool
	Error     string
	Errors    map[string]string
	Item      AdminSanctionRow
	Notice    string
}

// AdminAppeals — очередь апелляций.
type AdminAppeals struct {
	Bar    AdminBar
	Status string
	Notice string
	Error  string
	Items  []AdminAppealRow
	Prev   string
	Next   string
}

// AdminAppealRow — строка апелляции.
type AdminAppealRow struct {
	ID, SanctionID, ViewerID, IssuedBy                    int64
	Nickname, Kind, KindLabel, Reason, Body, Status, Note string
	At, Decided, Decider, Ends                            string
}

// AdminAppeal — карточка апелляции.
type AdminAppeal struct {
	Bar   AdminBar
	Item  AdminAppealRow
	Error string
	Note  string
}

// AdminViews — график и выгрузка просмотров за выбранное окно (ADR 0060).
type AdminViews struct {
	Days    int
	Total   int64
	PeakDay string
	Peak    int64
	CSVHref string
	Periods []AdminPeriod
	Points  []AdminViewPoint
	Chart   AdminChart
	Caption string
}

// AdminPeriod — пункт переключателя 7/30/90 дней.
type AdminPeriod struct {
	Days    int
	Label   string
	Href    string
	Current bool
}

// AdminViewPoint — строка таблицы «по дням».
type AdminViewPoint struct {
	Day   string
	Views int64
}

// AdminChart — геометрия SVG графика (без inline CSS/JS).
type AdminChart struct {
	ViewBox   string
	BaselineY string
	Bars      []AdminChartBar
	YTicks    []AdminChartTick
	XTicks    []AdminChartTick
}

// AdminChartBar — столбец одного дня.
type AdminChartBar struct {
	X, Y, W, H string
	Label      string
	Value      string
}

// AdminChartTick — подпись оси.
type AdminChartTick struct {
	X, Y  string
	Label string
}

// AdminStats — страница /admin/stats.
type AdminStats struct {
	Bar   AdminBar
	Views AdminViews
}
