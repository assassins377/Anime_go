package view

// ArticleList — публичный список /articles.
type ArticleList struct {
	Items        []ArticleItem
	Total        int
	Page         int
	PrevPage     int
	NextPage     int
	Year         int
	AnimeSlug    string
	YearOptions  []Option
	TitleOptions []Option
	CSRF         string
}

// ArticleItem — строка списка или закладки.
type ArticleItem struct {
	Slug       string
	Title      string
	Lead       string
	Date       string
	DateISO    string
	AnimeSlug  string
	AnimeTitle string
}

// ArticlePage — страница статьи.
type ArticlePage struct {
	ID         int64
	Slug       string
	Title      string
	Lead       string
	BodyHTML   string
	Date       string
	DateISO    string
	Edited     string
	Anime      Card // пустой Slug — нет связанного тайтла
	Likes      int
	Liked      bool
	Bookmarked bool
	Comments   []ArticleComment
	CSRF       string
	Notice     string
	Error      string
	FormBody   string
	FormErrors map[string]string
	MuteOn     bool // флаг user_mute: кнопки «Скрывать комментарии» (ADR 0094)
}

// ArticleComment — публичный комментарий (тело заранее экранируется шаблоном).
type ArticleComment struct {
	ID            int64
	ParentID      int64
	Author        string
	Body          string
	Date          string
	Edited        bool
	Own           bool
	Editable      bool
	AuthorID      int64 // внутренний id автора (0 — удалённый аккаунт); в HTML не выводится, нужен для mute (ADR 0094)
	MutedByViewer bool  // автор в списке скрытых этого зрителя: показывается заглушка
}

// ArticleBookmarks — /account/bookmarks.
type ArticleBookmarks struct {
	Items  []ArticleItem
	Notice string
	CSRF   string
}

// AdminArticles — очередь/список статей.
type AdminArticles struct {
	Bar    AdminBar
	Notice string
	Error  string
	Status string
	Query  string
	Page   int
	Pages  int
	Items  []AdminArticleRow
}

// AdminArticleRow — строка списка.
type AdminArticleRow struct {
	ID          int64
	Slug        string
	Title       string
	Status      string
	StatusLabel string
	Published   string
	AnimeTitle  string
}

// AdminArticleForm — создание и правка.
type AdminArticleForm struct {
	Bar          AdminBar
	Notice       string
	Error        string
	ID           int64
	Slug         string
	Title        string
	TitleEn      string
	Lead         string
	LeadEn       string
	Body         string
	BodyEn       string
	AnimeID      int64
	Status       string
	StatusLabel  string
	PublishedAt  string
	Errors       map[string]string
	AnimeOptions []Option
	PreviewHTML  string
	IsNew        bool
}

// AdminArticleRevisions — история правок.
type AdminArticleRevisions struct {
	Bar    AdminBar
	ID     int64
	Title  string
	Slug   string
	Items  []AdminRevisionRow
	Notice string
}

// AdminRevisionRow — строка истории.
type AdminRevisionRow struct {
	ID     int64
	Action string
	Title  string
	Status string
	Actor  string
	When   string
}

// AdminArticleRevision — просмотр одной правки.
type AdminArticleRevision struct {
	Bar       AdminBar
	ArticleID int64
	Title     string
	RevID     int64
	Action    string
	Actor     string
	When      string
	Slug      string
	Lead      string
	Body      string
	BodyHTML  string
	Status    string
	CSRF      string
}

// AdminArticleComments — очередь комментариев.
type AdminArticleComments struct {
	Bar    AdminBar
	Filter string
	Items  []AdminArticleComment
	Prev   string
	Next   string
	Notice string
}

// AdminArticleComment — строка очереди.
type AdminArticleComment struct {
	ID           int64
	ArticleID    int64
	ArticleSlug  string
	ArticleTitle string
	Author       string
	Body         string
	When         string
	Hidden       bool
	Deleted      bool
	Reported     bool
}
