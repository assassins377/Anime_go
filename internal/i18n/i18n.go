// Package i18n — простой каталог сообщений RU/EN для публичного интерфейса (ADR 0038).
// Админка всегда на русском и этот пакет не использует.
package i18n

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// Lang — код языка интерфейса.
type Lang string

const (
	RU Lang = "ru"
	EN Lang = "en"

	// CookieName — cookie выбора языка (Path=/, без префикса /en/ в URL).
	CookieName = "lang"
	// CookieMaxAge — около года.
	CookieMaxAge = 365 * 24 * 3600
)

// Parse принимает только "ru" и "en"; иначе русский (значение по умолчанию).
func Parse(s string) Lang {
	if s == string(EN) {
		return EN
	}
	return RU
}

// HTML — значение атрибута <html lang>.
func (l Lang) HTML() string {
	if l == EN {
		return "en"
	}
	return "ru"
}

func (l Lang) String() string { return l.HTML() }

type ctxKey struct{}

type reqInfo struct {
	Lang     Lang
	Path     string
	Content  bool // флаг i18n_en_content: английские поля контента
	Explicit bool // в запросе есть валидная cookie lang=ru|en
}

func writeInfo(ctx context.Context, upd func(*reqInfo)) context.Context {
	var info reqInfo
	if ctx != nil {
		if v, ok := ctx.Value(ctxKey{}).(reqInfo); ok {
			info = v
		}
	} else {
		ctx = context.Background()
	}
	upd(&info)
	if info.Path == "" {
		info.Path = "/"
	}
	return context.WithValue(ctx, ctxKey{}, info)
}

// With сохраняет язык и путь возврата (для переключателя) в контексте запроса.
func With(ctx context.Context, lang Lang, path string) context.Context {
	return writeInfo(ctx, func(i *reqInfo) {
		i.Lang = lang
		if path != "" {
			i.Path = path
		}
	})
}

// WithContent включает показ английского контента (ADR 0042), если флаг i18n_en_content включён.
func WithContent(ctx context.Context, on bool) context.Context {
	return writeInfo(ctx, func(i *reqInfo) { i.Content = on })
}

// ContentFrom — разрешён ли английский контент в этом запросе.
func ContentFrom(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	if v, ok := ctx.Value(ctxKey{}).(reqInfo); ok {
		return v.Content
	}
	return false
}

// LangFrom возвращает язык из контекста; без значения — русский.
func LangFrom(ctx context.Context) Lang {
	if ctx == nil {
		return RU
	}
	if v, ok := ctx.Value(ctxKey{}).(reqInfo); ok && v.Lang == EN {
		return EN
	}
	return RU
}

// ReturnPath — локальный путь для поля next переключателя.
func ReturnPath(ctx context.Context) string {
	if ctx == nil {
		return "/"
	}
	if v, ok := ctx.Value(ctxKey{}).(reqInfo); ok && v.Path != "" {
		return v.Path
	}
	return "/"
}

// FromRequest читает cookie; при выключенном флаге или неверном значении — русский.
func FromRequest(r *http.Request, enabled bool) Lang {
	if !enabled || r == nil {
		return RU
	}
	lang, ok := ReadCookie(r)
	if !ok {
		return RU
	}
	return lang
}

// ReadCookie возвращает язык из cookie, если значение ровно ru или en.
func ReadCookie(r *http.Request) (Lang, bool) {
	if r == nil {
		return RU, false
	}
	ck, err := r.Cookie(CookieName)
	if err != nil {
		return RU, false
	}
	switch strings.ToLower(strings.TrimSpace(ck.Value)) {
	case "en":
		return EN, true
	case "ru":
		return RU, true
	default:
		return RU, false
	}
}

// WithExplicit отмечает, что язык взят из явной cookie (для сохранения locale).
func WithExplicit(ctx context.Context, on bool) context.Context {
	return writeInfo(ctx, func(i *reqInfo) { i.Explicit = on })
}

// ExplicitFrom — язык cookie, если она была валидной ru|en.
func ExplicitFrom(ctx context.Context) (Lang, bool) {
	if ctx == nil {
		return RU, false
	}
	if v, ok := ctx.Value(ctxKey{}).(reqInfo); ok && v.Explicit {
		return v.Lang, true
	}
	return RU, false
}

// Cookie строит Set-Cookie для выбранного языка.
func Cookie(lang Lang, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    string(Parse(string(lang))),
		Path:     "/",
		MaxAge:   CookieMaxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// SafeNext принимает только локальный путь ("/…"), иначе "/". В отличие от
// server.SafeNext, "/age" разрешён: переключатель на возрастной странице должен
// оставлять человека на ней.
func SafeNext(next string) string {
	if len(next) == 0 || len(next) > 512 || next[0] != '/' || strings.HasPrefix(next, "//") || strings.ContainsAny(next, "\\\r\n\t") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return next
}

// T возвращает строку каталога текущего языка. Нет ключа в EN — русский, иначе сам ключ.
// args передаются в fmt.Sprintf.
func T(ctx context.Context, key string, args ...any) string {
	s := lookup(LangFrom(ctx), key)
	if len(args) == 0 {
		return s
	}
	return fmt.Sprintf(s, args...)
}

func lookup(lang Lang, key string) string {
	if m := catalog(lang); m != nil {
		if s, ok := m[key]; ok {
			return s
		}
	}
	if lang != RU {
		if s, ok := ru[key]; ok {
			return s
		}
	}
	return key
}

func catalog(lang Lang) map[string]string {
	if lang == EN {
		return en
	}
	return ru
}

// Pick выбирает английское значение, если язык EN и оно непустое; иначе русское.
func Pick(ctx context.Context, ruVal, enVal string) string {
	if LangFrom(ctx) == EN {
		if s := strings.TrimSpace(enVal); s != "" {
			return s
		}
	}
	return ruVal
}

// PickContent — как Pick, но только при включённом i18n_en_content.
func PickContent(ctx context.Context, ruVal, enVal string) string {
	if !ContentFrom(ctx) {
		return ruVal
	}
	return Pick(ctx, ruVal, enVal)
}

// SortTitleEN — сортировать каталог «По названию» по title_en (язык EN и флаг контента).
func SortTitleEN(ctx context.Context) bool {
	return ContentFrom(ctx) && LangFrom(ctx) == EN
}

// Keys — множество ключей каталога (для проверки полноты).
func Keys(lang Lang) []string {
	m := catalog(lang)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
