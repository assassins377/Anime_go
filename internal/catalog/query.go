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
	Genre string // одно значение; дубль первого из Genres, если их ровно один (совместимость)
	// Genres — выбранные жанры (OR). exclude — ни одного из исключённых (AND NOT).
	Genres, Exclude, Studios []string
	Year                     int // 0 = не задан; точный год (в т.ч. /years/{year})
	YearFrom, YearTo         int // 0 = не задан; диапазон, можно только одну границу
	Kind                     string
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
	slugOK := func(s string) bool { return len(s) <= 64 && genreRe.MatchString(s) }
	getMany := func(k string, okval func(string) bool) ([]string, error) {
		vs, ok := v[k]
		if !ok {
			return nil, nil
		}
		out := make([]string, 0, len(vs))
		seen := make(map[string]bool, len(vs))
		for _, raw := range vs {
			if !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
				return nil, ErrBadParam
			}
			s := strings.TrimSpace(raw)
			if s == "" {
				continue
			}
			if !okval(s) {
				return nil, ErrBadParam
			}
			if seen[s] {
				continue
			}
			seen[s] = true
			out = append(out, s)
		}
		if len(out) > MaxFilterValues {
			return nil, ErrBadParam
		}
		return out, nil
	}
	getYear := func(k string) (int, error) {
		s, ok, err := get(k)
		if err != nil || !ok {
			return 0, err
		}
		y, e := strconv.Atoi(s)
		if e != nil || y < MinYear || y > MaxYear {
			return 0, ErrBadParam
		}
		return y, nil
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
	if q.Genres, err = getMany("genre", slugOK); err != nil {
		return q, err
	}
	q.syncGenre()
	if q.Exclude, err = getMany("exclude", slugOK); err != nil {
		return q, err
	}
	if q.Studios, err = getMany("studio", slugOK); err != nil {
		return q, err
	}
	if overlap(q.Genres, q.Exclude) {
		return q, ErrBadParam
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
	if q.YearFrom, err = getYear("year_from"); err != nil {
		return q, err
	}
	if q.YearTo, err = getYear("year_to"); err != nil {
		return q, err
	}
	if q.Year != 0 && (q.YearFrom != 0 || q.YearTo != 0) {
		return q, ErrBadParam
	}
	if q.YearFrom != 0 && q.YearTo != 0 && q.YearFrom > q.YearTo {
		return q, ErrBadParam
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
	for _, g := range q.genreValues() {
		v.Add("genre", g)
	}
	for _, g := range q.Exclude {
		v.Add("exclude", g)
	}
	for _, s := range q.Studios {
		v.Add("studio", s)
	}
	if q.Year != 0 {
		v.Set("year", strconv.Itoa(q.Year))
	}
	if q.YearFrom != 0 {
		v.Set("year_from", strconv.Itoa(q.YearFrom))
	}
	if q.YearTo != 0 {
		v.Set("year_to", strconv.Itoa(q.YearTo))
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

func (q *Query) syncGenre() {
	if len(q.Genres) == 1 {
		q.Genre = q.Genres[0]
	} else {
		q.Genre = ""
	}
}

func (q Query) genreValues() []string {
	if len(q.Genres) > 0 {
		return q.Genres
	}
	if q.Genre != "" {
		return []string{q.Genre}
	}
	return nil
}

func overlap(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	seen := make(map[string]bool, len(a))
	for _, s := range a {
		seen[s] = true
	}
	for _, s := range b {
		if seen[s] {
			return true
		}
	}
	return false
}

// ApplyFiltersFlag при выключенном catalog_filters оставляет только уже существующие
// одиночные фильтры (genre, year, kind, status): лишние жанры, исключения, студии и
// диапазон года в выдачу и ссылки не попадают.
func ApplyFiltersFlag(q *Query, on bool) {
	if q == nil || on {
		return
	}
	if gs := q.genreValues(); len(gs) > 0 {
		q.Genres = gs[:1]
	} else {
		q.Genres = nil
	}
	q.syncGenre()
	q.Exclude, q.Studios = nil, nil
	q.YearFrom, q.YearTo = 0, 0
}

// ApplySortFlag подменяет sort=rating / sort=popular на значение по умолчанию,
// если соответствующий флаг выключен. Неизвестные значения sort по-прежнему
// отклоняет Parse (ErrBadParam → 400).
func ApplySortFlag(q *Query, ratings, popular bool) {
	if q == nil {
		return
	}
	if q.Sort == SortRating && !ratings {
		q.Sort = SortValues[0]
	}
	if q.Sort == SortPopular && !popular {
		q.Sort = SortValues[0]
	}
}

// VisibleSorts — пункты сортировки в форме: «По оценкам» и «По популярности»
// только при включённых флагах ratings и popular_sort.
func VisibleSorts(ratings, popular bool) []string {
	out := make([]string, 0, len(SortValues))
	for _, s := range SortValues {
		if s == SortRating && !ratings {
			continue
		}
		if s == SortPopular && !popular {
			continue
		}
		out = append(out, s)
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
