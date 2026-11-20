// Package catalog содержит правила публичного каталога L1.
package catalog

// AllowedParams — allowlist query-параметров каталога и поиска (docs/route-matrix.md).
var AllowedParams = []string{"q", "genre", "exclude", "studio", "year", "year_from", "year_to", "kind", "status", "sort", "page"}

// SortRating — сортировка «По оценкам» (ADR 0031). В интерфейсе только при флаге ratings.
const SortRating = "rating"

// SortPopular — сортировка «По популярности» (ADR 0058). В интерфейсе только при флаге popular_sort.
const SortPopular = "popular"

// PopularDays — окно популярности: последние календарные сутки UTC, включая сегодня
// (как PeriodDays у «В тренде», но 30, не 7). Совпадает со сроком хранения anime_view_daily.
const PopularDays = 30

// SortValues — допустимые значения sort; первое — по умолчанию.
// rating и popular принимаются всегда (закладка не даёт 400), но при выключенном
// флаге подменяются на значение по умолчанию (см. ApplySortFlag).
var SortValues = []string{"new", "year", "title", SortRating, SortPopular}

// StatusValues — допустимые значения status (enum release_status в БД).
var StatusValues = []string{"announced", "ongoing", "completed", "paused", "cancelled"}

// KindValues — допустимые значения kind (enum anime_kind в БД).
var KindValues = []string{"tv", "movie", "ova", "ona"}

// Лимиты пагинации и ввода.
const (
	PageSize    = 24
	MaxPageSize = 48
	MaxPage     = 500
	MaxQueryLen = 100
	MinYear     = 1950
	MaxYear     = 2100
	// MaxFilterValues — сколько значений можно передать в genre, exclude и studio (каждое).
	MaxFilterValues = 10
)
