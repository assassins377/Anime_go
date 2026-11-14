package catalog

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrBadParam — недопустимое значение параметра (→ 400).
var ErrBadParam = errors.New("bad query parameter")

var genreRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Query — разобранные и проверенные параметры каталога/поиска.
type Query struct {
	Q     string
	Genre string
	Year  int // 0 = не задан
	Kind  string
	// Status — статус выхода (release_status), пусто = любой.
	Status string
	Sort   string
	Page   int
}

// Limit — размер страницы; всегда ≤ MaxPageSize.
func (Query) Limit() int { return min(PageSize, MaxPageSize) }

// Offset — смещение для SQL.
func (q Query) Offset() int { return (q.Page - 1) * q.Limit() }

// Parse проверяет параметры по allowlist. Неизвестные игнорируются;
// повтор параметра или значение вне перечня → ErrBadParam.
func Parse(v url.Values) (Query, error) {
	q := Query{Sort: SortValues[0], Page: 1}
	get := func(k string) (string, bool, error) {
		vs, ok := v[k]
		if !ok {
			return "", false, nil
		}
		if len(vs) != 1 {
			return "", false, ErrBadParam
		}
		if !utf8.ValidString(vs[0]) || strings.IndexFunc(vs[0], unicode.IsControl) >= 0 {
			return "", false, ErrBadParam // NUL, \r, \n, \t и прочие управляющие символы
		}
		s := strings.TrimSpace(vs[0])
		return s, s != "", nil
	}
	var err error
	var s string
	var ok bool
	if s, ok, err = get("q"); err != nil {
		return q, err
	} else if ok {
		if utf8.RuneCountInString(s) > MaxQueryLen || !utf8.ValidString(s) {
			return q, ErrBadParam
		}
		q.Q = s
	}
	if s, ok, err = get("genre"); err != nil {
		return q, err
	} else if ok {
		if len(s) > 64 || !genreRe.MatchString(s) {
			return q, ErrBadParam
		}
		q.Genre = s
	}
	if s, ok, err = get("year"); err != nil {
		return q, err
	} else if ok {
		y, e := strconv.Atoi(s)
		if e != nil || y < MinYear || y > MaxYear {
			return q, ErrBadParam
		}
		q.Year = y
	}
	if s, ok, err = get("kind"); err != nil {
		return q, err
	} else if ok {
		if !slices.Contains(KindValues, s) {
			return q, ErrBadParam
		}
		q.Kind = s
	}
	if s, ok, err = get("status"); err != nil {
		return q, err
	} else if ok {
		if !slices.Contains(StatusValues, s) {
			return q, ErrBadParam
		}
		q.Status = s
	}
	if s, ok, err = get("sort"); err != nil {
		return q, err
	} else if ok {
		if !slices.Contains(SortValues, s) {
			return q, ErrBadParam
		}
		q.Sort = s
	}
	if s, ok, err = get("page"); err != nil {
		return q, err
	} else if ok {
		p, e := strconv.Atoi(s)
		if e != nil || p < 1 || p > MaxPage {
			return q, ErrBadParam
		}
		q.Page = p
	}
	return q, nil
}

// Values — параметры для ссылок (без значений по умолчанию), page задаётся отдельно.
func (q Query) Values(page int) url.Values {
	v := url.Values{}
	if q.Q != "" {
		v.Set("q", q.Q)
	}
	if q.Genre != "" {
		v.Set("genre", q.Genre)
	}
	if q.Year != 0 {
		v.Set("year", strconv.Itoa(q.Year))
	}
	if q.Kind != "" {
		v.Set("kind", q.Kind)
	}
	if q.Status != "" {
		v.Set("status", q.Status)
	}
	if q.Sort != SortValues[0] {
		v.Set("sort", q.Sort)
	}
	if page > 1 {
		v.Set("page", strconv.Itoa(page))
	}
	return v
}

// ApplySortFlag подменяет sort=rating на значение по умолчанию, если флаг ratings выключен.
// Неизвестные значения sort по-прежнему отклоняет Parse (ErrBadParam → 400).
func ApplySortFlag(q *Query, ratings bool) {
	if q != nil && q.Sort == SortRating && !ratings {
		q.Sort = SortValues[0]
	}
}

// VisibleSorts — пункты сортировки в форме: «По оценкам» только при включённом флаге ratings.
func VisibleSorts(ratings bool) []string {
	if ratings {
		return SortValues
	}
	out := make([]string, 0, len(SortValues)-1)
	for _, s := range SortValues {
		if s != SortRating {
			out = append(out, s)
		}
	}
	return out
}

// MinSubstringLen — с этой длины (в рунах) поиск ищет подстроку (GIN pg_trgm извлекает триграммы).
// Более короткий запрос ищет только начало названия: шаблон '%ab%' не даёт триграмм и
// заставил бы читать весь индекс, а 'ab%' даёт триграммы начала слова ("  a", " ab").
const MinSubstringLen = 3

// SearchPattern — готовый шаблон ILIKE для параметра q: экранированный текст,
// '%…%' при длине ≥ MinSubstringLen, иначе 'текст%' (префикс названия).
func SearchPattern(s string) string {
	e := LikePattern(s)
	if utf8.RuneCountInString(s) < MinSubstringLen {
		return e + "%"
	}
	return "%" + e + "%"
}

// AltSearchPattern — шаблон для «Других названий» (строки, каждой предшествует \n — см. миграцию 00012):
// подстрока — как SearchPattern, короткий запрос — начало любого из названий ('%\nтекст%').
func AltSearchPattern(s string) string {
	e := LikePattern(s)
	if utf8.RuneCountInString(s) < MinSubstringLen {
		return "%\n" + e + "%"
	}
	return "%" + e + "%"
}

// LikePattern экранирует спецсимволы ILIKE (\ % _).
func LikePattern(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
