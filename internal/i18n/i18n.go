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
	Lang Lang
	Path string
}

// With сохраняет язык и путь возврата (для переключателя) в контексте запроса.
func With(ctx context.Context, lang Lang, path string) context.Context {
	if path == "" {
		path = "/"
	}
	return context.WithValue(ctx, ctxKey{}, reqInfo{Lang: lang, Path: path})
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
	ck, err := r.Cookie(CookieName)
	if err != nil {
		return RU
	}
	return Parse(ck.Value)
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

// Keys — множество ключей каталога (для проверки полноты).
func Keys(lang Lang) []string {
	m := catalog(lang)
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
