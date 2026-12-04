package inactive

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestCompose — письмо на языке учётки: даты, ссылка на обычную форму входа, без токенов и секретов.
func TestCompose(t *testing.T) {
	last := time.Date(2024, 11, 3, 10, 0, 0, 0, time.UTC)
	del := time.Date(2027, 1, 3, 10, 0, 0, 0, time.UTC)
	ru := Compose(context.Background(), "https://lainlinux.ru/", "u@example.com", "ru", last, del)
	if ru.To != "u@example.com" || !strings.Contains(ru.Subject, "будет удалён") {
		t.Fatalf("ru: %+v", ru)
	}
	for _, w := range []string{"03.11.2024", "03.01.2027", "https://lainlinux.ru/account/login", "Удалённый аккаунт", "просто войдите"} {
		if !strings.Contains(ru.Text, w) {
			t.Errorf("ru text: нет %q", w)
		}
	}
	if !strings.Contains(ru.HTML, `href="https://lainlinux.ru/account/login"`) {
		t.Errorf("ru html: %s", ru.HTML)
	}
	if strings.Contains(ru.Text, "?t=") || strings.Contains(ru.Text, "token") || ru.ListUnsubscribe != "" {
		t.Fatal("в письме не должно быть токенов")
	}
	en := Compose(context.Background(), "https://lainlinux.ru", "u@example.com", "en", last, del)
	if !strings.Contains(en.Subject, "deleted") || strings.Contains(en.Text, "аккаунт") || !strings.Contains(en.Text, "03.01.2027") {
		t.Fatalf("en: %+v", en)
	}
}

func TestBackoffGrows(t *testing.T) {
	prev := time.Duration(0)
	for a := 1; a <= MaxAttempts; a++ {
		d := backoff(a)
		if d < prev {
			t.Fatalf("backoff(%d)=%v < %v", a, d, prev)
		}
		prev = d
	}
	if clipErr(strings.Repeat("я", 600)) != strings.Repeat("я", maxErrLen) {
		t.Fatal("clipErr")
	}
}
