// Package catalog содержит правила публичного каталога L1.
package catalog

// AllowedParams — allowlist query-параметров каталога и поиска (docs/route-matrix.md).
var AllowedParams = []string{"q", "genre", "exclude", "studio", "year", "year_from", "year_to", "kind", "status", "sort", "page"}

// SortRating — сортировка «По оценкам» (ADR 0031). В интерфейсе только при флаге ratings.
const SortRating = "rating"

// SortValues — допустимые значения sort; первое — по умолчанию.
// rating принимается всегда (закладка не даёт 400), но при выключенном флаге
// подменяется на значение по умолчанию (см. ApplySortFlag).
var SortValues = []string{"new", "year", "title", SortRating}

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
