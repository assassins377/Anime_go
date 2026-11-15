package i18n

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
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

func TestPickContentAndSort(t *testing.T) {
	en := With(context.Background(), EN, "/")
	if PickContent(en, "Русский", "English") != "Русский" {
		t.Fatal("без флага контента PickContent не должен брать EN")
	}
	on := WithContent(en, true)
	if PickContent(on, "Русский", "English") != "English" {
		t.Fatal("флаг+EN")
	}
	if PickContent(on, "Русский", "  ") != "Русский" {
		t.Fatal("пустое EN — fallback")
	}
	if !SortTitleEN(on) || SortTitleEN(en) || SortTitleEN(WithContent(With(context.Background(), RU, "/"), true)) {
		t.Fatal("SortTitleEN только при EN и флаге контента")
	}
	if Pick(en, "Русский", "English") != "English" {
		t.Fatal("обычный Pick не зависит от флага контента")
	}
}

func TestReadCookieAndExplicit(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := ReadCookie(r); ok {
		t.Fatal("нет cookie")
	}
	r.AddCookie(&http.Cookie{Name: CookieName, Value: "en"})
	if lang, ok := ReadCookie(r); !ok || lang != EN {
		t.Fatal("en cookie")
	}
	r2 := httptest.NewRequest(http.MethodGet, "/", nil)
	r2.AddCookie(&http.Cookie{Name: CookieName, Value: "fr"})
	if _, ok := ReadCookie(r2); ok {
		t.Fatal("невалидная cookie")
	}
	ctx := WithExplicit(With(context.Background(), EN, "/"), true)
	if lang, ok := ExplicitFrom(ctx); !ok || lang != EN {
		t.Fatal("ExplicitFrom")
	}
	if _, ok := ExplicitFrom(context.Background()); ok {
		t.Fatal("без флага explicit")
	}
}

func TestMailTemplatesRUAndEN(t *testing.T) {
	ru := With(context.Background(), RU, "/")
	en := With(context.Background(), EN, "/")
	if !strings.Contains(T(ru, "mail.reset.subject"), "Сброс") {
		t.Fatal("ru reset subject")
	}
	if !strings.Contains(T(en, "mail.reset.subject"), "Reset") {
		t.Fatal("en reset subject")
	}
	for _, lang := range []context.Context{ru, en} {
		_ = T(lang, "mail.reset.body", "https://example.test/account/reset?t=tok", "60")
		_ = T(lang, "mail.confirm.body", "https://example.test/account/confirm?t=tok")
		_ = T(lang, "mail.invite.body", "https://example.test/account/invite?t=tok", "2027-02-11 12:00")
		_ = T(lang, "mail.regnotice.body")
		_ = T(lang, "mail.confirm.subject")
		_ = T(lang, "mail.invite.subject")
		_ = T(lang, "mail.regnotice.subject")
		_ = T(lang, "mail.feedback_reply.subject", "FB-TEST0001")
		_ = T(lang, "mail.feedback_reply.intro", "FB-TEST0001")
		_ = T(lang, "mail.feedback_reply.quote_label")
		_ = T(lang, "mail.feedback_reply.footer")
	}
	if strings.Contains(T(en, "mail.confirm.body", "https://x"), "подтвердить") {
		t.Fatal("en confirm body всё ещё на русском")
	}
	if !strings.Contains(T(en, "mail.feedback_reply.subject", "FB-X"), "Reply") || strings.Contains(T(en, "mail.feedback_reply.intro", "FB-X"), "обращение") {
		t.Fatal("en feedback reply всё ещё на русском")
	}
}
