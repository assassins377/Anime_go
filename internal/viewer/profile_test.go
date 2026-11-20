package viewer

import "testing"

func TestNormalizeBio(t *testing.T) {
	ok, err := NormalizeBio("  Привет, это я.\n\n\nВторая строка  ")
	if err != nil {
		t.Fatal(err)
	}
	if ok != "Привет, это я.\n\nВторая строка" {
		t.Fatalf("%q", ok)
	}
	if s, err := NormalizeBio("   "); err != nil || s != "" {
		t.Fatalf("пусто: %q %v", s, err)
	}
	if _, err := NormalizeBio("<b>hi</b>"); err != ErrBio {
		t.Fatalf("html: %v", err)
	}
	if _, err := NormalizeBio("смотри https://example.com"); err != ErrBio {
		t.Fatalf("url: %v", err)
	}
	if _, err := NormalizeBio("www.example.com страница"); err != ErrBio {
		t.Fatalf("www: %v", err)
	}
	long := make([]rune, BioMax+1)
	for i := range long {
		long[i] = 'я'
	}
	if _, err := NormalizeBio(string(long)); err != ErrBio {
		t.Fatalf("длина: %v", err)
	}
	ok2, err := NormalizeBio(string(long[:BioMax]))
	if err != nil || len([]rune(ok2)) != BioMax {
		t.Fatalf("граница: %v %d", err, len([]rune(ok2)))
	}
}

func TestNewPublicID(t *testing.T) {
	a, err := NewPublicID()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewPublicID()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidPublicID(a) || !ValidPublicID(b) {
		t.Fatalf("%q %q", a, b)
	}
	if a == b {
		t.Fatal("коды совпали")
	}
	if ValidPublicID("") || ValidPublicID("xyz") || ValidPublicID("ABCDEF0123456789ABCDEF0123456789") {
		t.Fatal("заглавные и короткий код не должны проходить")
	}
}
