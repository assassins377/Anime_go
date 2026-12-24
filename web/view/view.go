// Package view содержит DTO для шаблонов. Шаблоны и хэндлеры не видят моделей БД.
package view

import (
	"context"
	"fmt"
	"goanime/internal/i18n"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Flags — видимость элементов матрицы 1.3 (только то, что нужно шаблонам).
type Flags struct {
	SiteNotice           bool
	AuthUI               bool
	Feedback             bool
	I18nEN               bool
	Articles             bool
	Ratings              bool
	OpenRegistration     bool // L3: форма регистрации без приглашения (ADR 0018)
	EpisodeComments      bool // L4: комментарии к сериям (ADR 0036)
	Moderation           bool // L4: жалобы, санкции, апелляции (ADR 0036)
	TrendingAuto         bool // L4: автоматический «В тренде» (ADR 0040)
	WatchProgress        bool // L3: кнопка «Продолжить» на странице тайтла (ADR 0044)
	CatalogFilters       bool // L3: расширенные фильтры каталога (ADR 0046)
	PWA                  bool // L3: манифест и service worker (ADR 0048)
	FeedbackReplies      bool // L3: ответ на обращение из админки (ADR 0050)
	EpisodeNotifications bool // L3: письма о новых сериях, кнопка «Следить» (ADR 0052)
	PublicProfiles       bool // L3: публичные профили /u/{код} (ADR 0054)
	AvatarPremoderation  bool // L3: новый аватар виден после одобрения персоналом (ADR 0076); действует при PublicProfiles
	Favorites            bool // L3: избранное (ADR 0056)
	Watchlist            bool // L3: список «Буду смотреть» (ADR 0080)
	PopularSort          bool // L3: сортировка каталога «По популярности» (ADR 0058)
	TitleFrames          bool // L3: галерея кадров на странице тайтла (ADR 0073)
	AccountSelfService   bool // L4: выгрузка своих данных и удаление аккаунта (ADR 0087)
	OAuthLogin           bool // L4: вход через Google, Яндекс ID и VK ID (ADR 0090); кнопки — только у провайдеров с ключами
	InAppNotifications   bool // L4: уведомления на сайте — колокольчик в шапке и список (ADR 0092)
	UserMute             bool // L4: пользовательский mute — скрыть комментарии другого зрителя для себя (ADR 0094)
	SocialFeed           bool // L5: социальная лента активности /feed (ADR 0097)
}

// Card — карточка тайтла.
type Card struct {
	Slug      string
	Title     string
	KindLabel string
	Year      int
	AgeRating string
	CoverURL  string
	Badge     string // бейдж «ТОП-n» / «TOP-n» или вид связи («Сиквел»)
	// Status — код release_status (класс status--<код>), StatusLabel — по-русски («Вышел»); пусто — не показывать.
	Status      string
	StatusLabel string
	// ID — id тайтла (для пакетной подстановки оценок); Score/Votes — «★ 4.3 (128)», только при флаге
	// ratings и достаточном числе оценок (ADR 0031); пусто — строки оценки нет.
	ID    int64
	Score string
	Votes int
}

// URL — ссылка на страницу тайтла.
func (c Card) URL() string { return "/anime/" + c.Slug }

// ScoreLabel — доступное имя оценки на карточке: «Оценка 4.3 из 5, 128 оценок».
func (c Card) ScoreLabel(ctx context.Context) string {
	return RatingSummary{Votes: c.Votes, Score: c.Score}.Label(ctx)
}

// EpisodeItem — строка «Последние серии».
type EpisodeItem struct {
	AnimeSlug  string
	AnimeTitle string
	Number     int
	Date       string
	DateISO    string // для <time datetime>
	CoverURL   string
}

// URL — ссылка на страницу эпизода.
func (e EpisodeItem) URL() string { return fmt.Sprintf("/anime/%s/episodes/%d", e.AnimeSlug, e.Number) }

// Facet — пункт боковой колонки со счётчиком.
type Facet struct {
	Label string
	URL   string
	Count int
}

// Home — данные главной.
// ContinueItem — карточка блока «Продолжить просмотр» на главной (ADR 0030).
type ContinueItem struct {
	EpisodeID  int64
	AnimeTitle string
	Number     int
	Percent    int
	CoverURL   string
	URL        string
}

// HideURL — POST «Убрать» эту карточку (номер серии в каталоге — внутренний id записи прогресса).
func (e ContinueItem) HideURL() string {
	return fmt.Sprintf("/account/continue/%d", e.EpisodeID)
}

// HideLabel — доступное имя кнопки «Убрать» (название экранирует шаблон).
func (e ContinueItem) HideLabel(ctx context.Context) string {
	return i18n.T(ctx, "home.hide_label", e.AnimeTitle, e.Number)
}

type Home struct {
	LatestEpisodes []EpisodeItem
	Featured       []Card
	NewInCatalog   []Card
	Genres         []Facet
	Years          []Facet
	Kinds          []Facet
	// Continue — незавершённые серии текущего зрителя; пусто у гостя и при выключенном показе.
	Continue []ContinueItem
	// CSRF — токен формы «Убрать»; пусто у гостя (формы нет).
	CSRF string
	// TopRated — «Топ по оценкам» (флаг ratings, ADR 0031); пусто — блока нет.
	TopRated []Card
	// FeaturedAuto — блок сформирован автоматически (заголовок «В тренде», ADR 0040).
	// FeaturedFallback — мало просмотров: показаны новейшие доступные в стране, без бейджей.
	FeaturedAuto     bool
	FeaturedFallback bool
}

// Page — общие данные layout.
type Page struct {
	Title string
	Flags Flags
	// Indexable — страница разрешена к индексации (только /help, /privacy, /terms; ADR 0001).
	Indexable bool
	// Section — активный пункт навигации: home, catalog, genres.
	Section string
	// Description — meta description; пусто — по заголовку (Desc).
	Description string
	// Viewer — имя вошедшего зрителя для шапки (никнейм или «Аккаунт»); пусто — гость. Только при auth_ui.
	Viewer string
}

// Desc — meta description страницы: Description (обрезанный до 160 символов) или описание по заголовку.
func (p Page) Desc() string {
	d := strings.Join(strings.Fields(p.Description), " ")
	if d == "" {
		return p.Title + " — Hentaiplus: каталог аниме для взрослых (18+), только собственный и лицензированный контент."
	}
	if r := []rune(d); len(r) > 160 {
		d = strings.TrimRight(string(r[:157]), " ,.;:—-") + "…"
	}
	return d
}

// YearGroup — годы одного десятилетия для боковой колонки.
type YearGroup struct {
	Label string // «2020-е»
	Years []Facet
	Count int // тайтлов за десятилетие (сумма по годам)
}

// YearGroups группирует h.Years (по убыванию) по десятилетиям.
func (h Home) YearGroups(ctx context.Context) []YearGroup {
	var gs []YearGroup
	for _, y := range h.Years {
		n, err := strconv.Atoi(y.Label)
		if err != nil {
			continue
		}
		l := i18n.T(ctx, "year.decade", n/10*10)
		if len(gs) == 0 || gs[len(gs)-1].Label != l {
			gs = append(gs, YearGroup{Label: l})
		}
		gs[len(gs)-1].Years = append(gs[len(gs)-1].Years, y)
		gs[len(gs)-1].Count += y.Count
	}
	return gs
}

// FrameURL — собственная заглушка кадра (для плиток жанров) по порядковому номеру.
func FrameURL(i int) string {
	return fmt.Sprintf("/static/placeholders/frame-%02d.svg", i%8+1)
}

// StatusClass — CSS-класс статуса выхода; неизвестный код → только базовый класс.
func StatusClass(s string) string {
	if releaseKey(s) == "" {
		return "status"
	}
	return "status status--" + s
}

func releaseKey(s string) string {
	switch s {
	case "announced", "ongoing", "completed", "paused", "cancelled":
		return "status." + s
	}
	return ""
}

// ReleaseLabel переводит статус выхода (enum release_status).
func ReleaseLabel(ctx context.Context, s string) string {
	if k := releaseKey(s); k != "" {
		return i18n.T(ctx, k)
	}
	return ""
}

// RelationLabel переводит вид связи тайтлов (enum relation_kind).
func RelationLabel(ctx context.Context, s string) string {
	switch s {
	case "sequel", "prequel", "side_story", "spin_off", "movie", "alternative":
		return i18n.T(ctx, "rel."+s)
	}
	if s == "" {
		return i18n.T(ctx, "rel.other")
	}
	return i18n.T(ctx, "rel.other")
}

// KindLabel переводит тип тайтла.
func KindLabel(ctx context.Context, kind string) string {
	switch kind {
	case "tv", "movie", "ova", "ona":
		return i18n.T(ctx, "kind."+kind)
	}
	return kind
}

// PosterPrefix — URL-путь постеров; файлы из APP_POSTERS_DIR (в git не хранятся) отдаёт приложение за возрастным барьером.
const PosterPrefix = "/media/posters/"

var posters map[string]bool

// LoadPosters запоминает, для каких slug есть файл <slug>.webp в dir. Пустой dir — постеров нет.
// Вызывается один раз при старте (до обработки запросов); после добавления постеров нужен перезапуск.
func LoadPosters(dir string) (int, error) {
	posters = nil
	if dir == "" {
		return 0, nil
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	set := map[string]bool{}
	for _, e := range ents {
		slug, ok := strings.CutSuffix(e.Name(), ".webp")
		if ok && e.Type().IsRegular() && posterSlug.MatchString(slug) {
			set[slug] = true
		}
	}
	posters = set
	return len(set), nil
}

var posterSlug = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Загруженные из админки постеры (ADR 0008): slug → случайный ключ файла <key>.webp.
var (
	uploadedMu sync.RWMutex
	uploaded   = map[string]string{}
)

// SetUploadedPosters заменяет карту загруженных постеров (при старте, из БД).
func SetUploadedPosters(m map[string]string) {
	uploadedMu.Lock()
	defer uploadedMu.Unlock()
	uploaded = make(map[string]string, len(m))
	for k, v := range m {
		uploaded[k] = v
	}
}

// SetUploadedPoster — постер тайтла загружен (key) или удалён (key == "").
func SetUploadedPoster(slug, key string) {
	uploadedMu.Lock()
	defer uploadedMu.Unlock()
	if key == "" {
		delete(uploaded, slug)
	} else {
		uploaded[slug] = key
	}
}

// UploadedPosterURL — адрес загруженного постера ("" — нет).
func UploadedPosterURL(slug string) string {
	uploadedMu.RLock()
	defer uploadedMu.RUnlock()
	if k, ok := uploaded[slug]; ok {
		return PosterPrefix + k + ".webp"
	}
	return ""
}

// Cover — постер тайтла (загруженный в админке, затем файл <slug>.webp), иначе SVG-заглушка по id.
func Cover(id int64, slug string) string {
	if u := UploadedPosterURL(slug); u != "" {
		return u
	}
	if posters[slug] {
		return PosterPrefix + slug + ".webp"
	}
	return CoverURL(id)
}

// CoverURL — собственная заглушка обложки по id (web/static/placeholders).
func CoverURL(id int64) string {
	return fmt.Sprintf("/static/placeholders/cover-%02d.svg", id%20+1)
}

// Option — пункт <select> фильтра.
type Option struct {
	Value    string
	Label    string
	Selected bool
}

// Listing — данные из БД для страницы каталога/поиска.
type Listing struct {
	Cards          []Card
	Total          int
	GenreOptions   []Option
	YearOptions    []Option
	StudioOptions  []Option
	ExcludeOptions []Option
}

// PageLink — ссылка пагинации.
type PageLink struct {
	Label   string
	URL     string
	Current bool
}

// CatalogPage — всё для шаблона каталога/поиска.
type CatalogPage struct {
	Listing
	Action          string // /catalog или /search
	Heading         string
	Lead            string // подпись под заголовком (только /search)
	Q               string
	Searched        bool // /search: был ли запрос
	KindOptions     []Option
	StatusOptions   []Option
	SortOptions     []Option
	YearFromOptions []Option
	YearToOptions   []Option
	Pages           []PageLink
	Page            int
	TotalPages      int
}

// Named — slug + имя (жанр, студия).
type Named struct {
	Slug string
	Name string
}

// EpisodeRef — эпизод в списке тайтла.
type EpisodeRef struct {
	Number int
	Title  string
	Date   string
	URL    string
}

// TitleProgress — кнопка «Продолжить» и очистка прогресса на странице тайтла (ADR 0044).
type TitleProgress struct {
	URL    string // пусто — кнопки нет
	Number int
	CSRF   string
	Clear  bool
	Notice string
}

// TitleFollow — кнопка «Следить» на странице тайтла (ADR 0052).
type TitleFollow struct {
	On        bool // флаг включён — блок есть
	Guest     bool // нет сессии — ссылка на вход
	Following bool
	Confirmed bool
	CSRF      string
	LoginURL  string
	Notice    string
}

// TitleFavorite — кнопка «В избранное» на странице тайтла (ADR 0056).
type TitleFavorite struct {
	On       bool
	Guest    bool
	OnList   bool
	CSRF     string
	LoginURL string
	Notice   string
}

// TitleWatchlist — кнопка «Буду смотреть» на странице тайтла (ADR 0080).
type TitleWatchlist struct {
	On       bool
	Guest    bool
	OnList   bool
	CSRF     string
	LoginURL string
	Notice   string
}

// AnimePage — страница тайтла.
type AnimePage struct {
	ID    int64
	Slug  string
	Title string
	// AltTitles — «Другие названия» (оригинальное, английское …), в порядке ввода.
	AltTitles []string
	Synopsis  string
	KindLabel string
	Year      int
	AgeRating string
	CoverURL  string
	Genres    []Named
	Studios   []Named
	Episodes  []EpisodeRef
	// StatusLabel — статус выхода; Related — опубликованные связанные тайтлы (Badge — вид связи).
	Status      string
	StatusLabel string
	Related     []Card
	// Rating — блок «Оценка» (флаг ratings, ADR 0031); On=false — блока нет.
	Rating RatingBlock
	// Progress — «Продолжить» и очистка прогресса (флаг watch_progress, ADR 0044).
	Progress TitleProgress
	// Follow — кнопка «Следить» (флаг episode_notifications, ADR 0052); On=false — блока нет.
	Follow TitleFollow
	// Favorite — кнопка «В избранное» (флаг favorites, ADR 0056); On=false — блока нет.
	Favorite TitleFavorite
	// Watchlist — кнопка «Буду смотреть» (флаг watchlist, ADR 0080); On=false — блока нет.
	Watchlist TitleWatchlist
	// Frames — галерея кадров (флаг title_frames, ADR 0073); пусто — секции нет.
	Frames []TitleFrame
}

// TitleFrame — кадр на странице тайтла (уменьшенная копия и полный файл).
type TitleFrame struct {
	URL, ThumbURL, Alt string
}

// EpisodePage — страница эпизода (только метаданные, видео в L1 нет).
type EpisodePage struct {
	AnimeSlug  string
	AnimeTitle string
	CoverURL   string
	Number     int
	Title      string // только собственное название (EpisodeTitle), иначе ""
	Date       string
	Prev, Next string // URL соседних опубликованных эпизодов или ""
	ID         int64
	Player     Player
	// Comments — тред комментариев при флаге episode_comments; Allowed=false — нет прав/гость.
	Comments CommentThread
}

// Состояния плеера на странице серии (ADR 0013).
const (
	PlayerNone     = ""          // просмотра на сайте нет (APP_ADMIN выключен) — блока нет
	PlayerOff      = "off"       // выключатель APP_PLAYBACK
	PlayerGuest    = "guest"     // нет сессии с подтверждённым вторым фактором
	PlayerNotReady = "not_ready" // HLS ещё не готов
	PlayerReady    = "ready"
)

// Player — плеер серии: Src — master.m3u8 этого эпизода (тот же сайт).
type Player struct {
	State string
	Src   string
	Login string // вход зрителя с возвратом на серию (гость; ADR 0014)
	// Resume — с какой секунды продолжить (0 — с начала); SaveURL — куда player.js сохраняет
	// позицию (только зритель; ADR 0017).
	Resume  int
	SaveURL string
	// ViewURL — маяк уникального просмотра (POST /views/{id}, только confirmed-зритель, флаг trending_auto).
	ViewURL string
	// GeoCredit — ссылка на DB-IP: страница использовала результат базы DB-IP Lite (CC BY 4.0; ADR 0022).
	GeoCredit bool
}

// SplitAltTitles — строки поля alt_titles (по одной на строку) без пустых.
func SplitAltTitles(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// genericEpisodeTitle — заглушки вместо названия серии: «Серия 3», «3 серия», «Эпизод 3», «Фильм».
var genericEpisodeTitle = regexp.MustCompile(`(?i)^(?:(?:серия|эпизод|episode)\s*\d+|\d+\s*(?:серия|эпизод)|фильм)\.?$`)

// EpisodeTitle — собственное название серии или "", если это заглушка (номер и так показан).
func EpisodeTitle(title string) string {
	t := strings.TrimSpace(title)
	if genericEpisodeTitle.MatchString(t) {
		return ""
	}
	return t
}

// AgePage — форма подтверждения возраста.
type AgePage struct {
	Next string
	CSRF string
}

// LegalDoc — тело юридической страницы (/privacy, /terms): безопасный HTML из встроенного Markdown
// (internal/legaltext) и оглавление по разделам. У /help не используется.
type LegalDoc struct {
	HTML string
	TOC  []LegalTOCItem
}

// LegalTOCItem — пункт оглавления: якорь и заголовок раздела.
type LegalTOCItem struct {
	ID    string
	Title string
}

// AssetVersion — короткий хеш web/static/app.css, задаётся при старте сервера (сброс кэша браузера после деплоя).
var AssetVersion string

// CSSURL — адрес таблицы стилей с версией (?v=хеш), если версия известна.
func CSSURL() string {
	if AssetVersion == "" {
		return "/static/app.css"
	}
	return "/static/app.css?v=" + AssetVersion
}

// LoginPage — форма входа администратора (ADR 0005). Error — одно общее сообщение для всех отказов.
type LoginPage struct {
	CSRF         string
	Error        string
	Username     string
	PasskeyLogin bool // кнопка «Войти по ключу» (ADR 0062); пароль остаётся
}

// TOTPVerify — ввод кода из приложения или кода восстановления.
type TOTPVerify struct {
	CSRF    string
	Error   string
	Passkey bool // у учётки есть ключи доступа: кнопка «Войти с ключом» (ADR 0023), код остаётся
	// PasskeyOnly — APP_ADMIN_PASSKEY_REQUIRED и у учётки есть ключ: формы кода нет (ADR 0027).
	PasskeyOnly bool
}

// EnrollCode — /admin/enroll: ввод кода регистрации первого ключа (ADR 0027).
type EnrollCode struct {
	CSRF  string
	Error string
}

// EnrollKey — /admin/enroll/key: регистрация ключа по принятому коду.
type EnrollKey struct {
	CSRF     string
	Username string
	Expires  string
	Error    string
	Done     bool // ключ добавлен, сессии учётки завершены
}

// TOTPSetup — настройка TOTP: QR (SVG на сервере), секрет для ручного ввода, форма кода.
type TOTPSetup struct {
	CSRF   string
	Error  string
	Secret string
	QR     QR
}

// RecoveryCodes — одноразовые коды, показываются один раз после настройки.
type RecoveryCodes struct {
	Codes []string
}

// hls.js — своя копия (web/static/vendor, без CDN), версия закреплена; SRI — sha384 файла
// (сверяется тестом TestVendoredHLSJS). Обновление — ADR 0013.
const (
	HLSJS          = "/static/vendor/hls.js-1.5.20/hls.min.js" // полная сборка: WebVTT и альтернативные аудиодорожки (ADR 0026)
	HLSJSIntegrity = "sha384-V5ruNBgmYcC3SJRUQeNykAAAgde5gOFq/Hu0CZj7bygDP0yRIhkvX8+w0u/7mRvr"
)

// PasskeyVersion — короткий хеш web/static/passkey.js (задаётся при старте сервера).
var PasskeyVersion string

// PasskeyJS — адрес passkey.js с версией (ADR 0023).
func PasskeyJS() string {
	if PasskeyVersion == "" {
		return "/static/passkey.js"
	}
	return "/static/passkey.js?v=" + PasskeyVersion
}

// PlayerVersion — короткий хеш web/static/player.js (задаётся при старте сервера).
var PlayerVersion string

// FramesVersion — короткий хеш web/static/frames.js (задаётся при старте сервера).
var FramesVersion string

// PlayerJS — адрес скрипта плеера с версией (сброс кэша после деплоя).
func PlayerJS() string {
	if PlayerVersion == "" {
		return "/static/player.js"
	}
	return "/static/player.js?v=" + PlayerVersion
}

// PWAVersion — короткий хеш web/static/pwa.js (задаётся при старте сервера).
var PWAVersion string

// PWAJS — адрес скрипта регистрации service worker с версией (ADR 0048).

// FramesJS — адрес скрипта лайтбокса кадров с версией (сброс кэша после деплоя).
func FramesJS() string {
	if FramesVersion == "" {
		return "/static/frames.js"
	}
	return "/static/frames.js?v=" + FramesVersion
}

func PWAJS() string {
	if PWAVersion == "" {
		return "/static/pwa.js"
	}
	return "/static/pwa.js?v=" + PWAVersion
}

// Comment — публичный комментарий (статья или серия); автор — ник или «Зритель», без почты.
type Comment struct {
	ID, ParentID          int64
	Body, Author, Date    string
	Edited, Own, Editable bool
	AuthorID              int64 // внутренний id автора (0 — удалённый аккаунт); в HTML не выводится, нужен для mute (ADR 0094)
	MutedByViewer         bool  // автор в списке скрытых этого зрителя: показывается заглушка
}

// CommentThread — список комментариев на странице серии.
type CommentThread struct {
	Allowed                   bool
	EpisodeID                 int64
	AnimeSlug                 string
	Number                    int
	Comments                  []Comment
	CSRF                      string
	FormBody                  string
	FormErrors                map[string]string
	Notice, Error, GuestLogin string
	CanPost                   bool // подтверждённый зритель без санкции «комментарии»
	Muted                     bool
	MutedText                 string
	MuteOn                    bool // флаг user_mute: кнопки «Скрывать комментарии» (ADR 0094)
}

// SanctionNotice — действующее ограничение, которое видит зритель (причина и срок, без внутренних имён).
type SanctionNotice struct {
	ID        int64
	Kind      string
	KindLabel string
	Reason    string
	Since     string
	Until     time.Time // zero — бессрочно
	UntilText string
	CanAppeal bool
	AppealURL string
}

// AppealForm — форма апелляции на /account/appeals.
type AppealForm struct {
	CSRF       string
	Sanction   SanctionNotice
	Body       string
	FormErrors map[string]string
	Error      string
	Notice     string
}

// IsDemoSlug — демонстрационная карточка каталога (ADR 0072, слаг с префиксом demo-).
func IsDemoSlug(slug string) bool {
	return strings.HasPrefix(slug, "demo-")
}

// FeedTab — вкладка фильтра ленты (ADR 0097).
type FeedTab struct {
	Kind, Label, Href string
	Active            bool
}

// FeedItem — запись социальной ленты (только публичные поля).
type FeedItem struct {
	Kind, KindLabel   string
	Actor, ActorURL   string // автор комментария или владелец избранного; ActorURL — только открытый профиль
	ActorAvatar       string // URL одобренного аватара; пусто — буква
	ActorInitial      string
	Target, TargetURL string
	EpisodeNumber     int
	Snippet           string // фрагмент комментария, простой текст
	When, WhenISO     string
}

// Feed — страница /feed.
type Feed struct {
	Kind             string
	Tabs             []FeedTab
	Items            []FeedItem
	Page             int
	HasPrev, HasNext bool
	PrevURL, NextURL string
}
