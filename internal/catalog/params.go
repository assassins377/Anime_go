// Package catalog содержит правила публичного каталога L1.
package catalog

// AllowedParams — allowlist query-параметров каталога и поиска (docs/route-matrix.md).
var AllowedParams = []string{"q", "genre", "year", "kind", "status", "sort", "page"}

// SortValues — допустимые значения sort; первое — по умолчанию.
var SortValues = []string{"new", "year", "title"}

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
)
