package i18n

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"testing"
)

func TestCatalogKeysMatch(t *testing.T) {
	rk, ek := mapKeys(ru), mapKeys(en)
	if len(rk) == 0 || len(ek) == 0 {
		t.Fatal("пустой каталог")
	}
	if len(rk) != len(ek) {
		t.Errorf("число ключей: ru=%d en=%d", len(rk), len(ek))
	}
	for _, k := range rk {
		if _, ok := en[k]; !ok {
			t.Errorf("в EN нет ключа %q", k)
		}
	}
	for _, k := range ek {
		if _, ok := ru[k]; !ok {
			t.Errorf("в RU нет ключа %q", k)
		}
	}
}

func mapKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if k == "" || v == "" {
			// пустое значение допустимо только если сознательно; здесь все непустые
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func TestTDefaultRussian(t *testing.T) {
	if got := T(context.Background(), "nav.catalog"); got != "Каталог" {
		t.Fatalf("default: %q", got)
	}
	ctx := With(context.Background(), EN, "/catalog")
	if got := T(ctx, "nav.catalog"); got != "Catalog" {
		t.Fatalf("en: %q", got)
	}
	if ReturnPath(ctx) != "/catalog" {
		t.Fatalf("path: %q", ReturnPath(ctx))
	}
}

func TestPick(t *testing.T) {
	ctx := With(context.Background(), EN, "/")
	if Pick(ctx, "Русский", "English Title") != "English Title" {
		t.Fatal("en value")
	}
	if Pick(ctx, "Русский", "  ") != "Русский" {
		t.Fatal("fallback empty en")
	}
	if Pick(context.Background(), "Русский", "English Title") != "Русский" {
		t.Fatal("ru ignores en")
	}
}

func TestParseAndCookie(t *testing.T) {
	if Parse("en") != EN || Parse("ru") != RU || Parse("fr") != RU || Parse("") != RU {
		t.Fatal("Parse")
	}
	ck := Cookie(EN, true)
	if ck.Name != CookieName || ck.Value != "en" || ck.Path != "/" || !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie: %+v", ck)
	}
}

func TestFromRequest(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "en"})
	if FromRequest(r, false) != RU {
		t.Fatal("flag off ignores cookie")
	}
	if FromRequest(r, true) != EN {
		t.Fatal("flag on reads cookie")
	}
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	if FromRequest(r2, true) != RU {
		t.Fatal("no cookie")
	}
}

func TestSafeNext(t *testing.T) {
	if SafeNext("/age?next=%2Fcatalog") != "/age?next=%2Fcatalog" {
		t.Fatal("age allowed")
	}
	if SafeNext("https://evil.example/") != "/" || SafeNext("//evil") != "/" || SafeNext("/\\n") != "/" {
		t.Fatal("reject")
	}
	if SafeNext("/catalog?q=a") != "/catalog?q=a" {
		t.Fatal("local query")
	}
}

func TestSprintf(t *testing.T) {
	ctx := With(context.Background(), EN, "/")
	if got := T(ctx, "ep.n", 3); got != "Episode 3" {
		t.Fatalf("got %q", got)
	}
}
