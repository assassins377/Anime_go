package viewer

import "testing"

func TestNormalizeEmail(t *testing.T) {
	for in, want := range map[string]string{" A.B+x@Example.COM ": "a.b+x@example.com", "u@sub.example.org": "u@sub.example.org"} {
		if got, ok := NormalizeEmail(in); !ok || got != want {
			t.Errorf("%q → %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", "a", "a@b", "a@@b.c", "a b@c.d", "a@b.c\r\nBcc: x@y.z", "<a@b.c>", "Имя <a@b.c>"} {
		if _, ok := NormalizeEmail(bad); ok {
			t.Errorf("%q принят", bad)
		}
	}
}

func TestTokenFormat(t *testing.T) {
	tok, err := newToken()
	if err != nil || len(tok) != 43 || !validToken(tok) {
		t.Fatal(tok, err)
	}
	for _, bad := range []string{"", tok[:42], tok + "a", tok[:42] + "!"} {
		if validToken(bad) {
			t.Errorf("%q принят", bad)
		}
	}
	if emailKey("vem:", "a@b.c") == emailKey("vem:", "b@b.c") || len(ipKey("vip:", string(make([]byte, 200)))) > 100 {
		t.Fatal("ключи лимитов")
	}
}

func TestPasswordPolicy(t *testing.T) {
	if checkPassword("short") == nil || checkPassword(string(make([]byte, 257))) == nil || checkPassword("twelve chars") != nil {
		t.Fatal("политика пароля")
	}
}
