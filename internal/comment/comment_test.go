package comment

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestClean(t *testing.T) {
	if _, err := Clean(context.Background(), "ab"); err == nil {
		t.Fatal("короткий текст принят")
	}
	if _, err := Clean(context.Background(), strings.Repeat("я", Max+1)); err == nil {
		t.Fatal("длинный текст принят")
	}
	s, err := Clean(context.Background(), "  привет\r\nмир  ")
	if err != nil || s != "привет\nмир" {
		t.Fatalf("нормализация: %q %v", s, err)
	}
	if _, err := Clean(context.Background(), "ok\x00x"); err == nil {
		t.Fatal("нулевой байт принят")
	}
}

func TestReasonLabel(t *testing.T) {
	if !validReason("spam") || validReason("hack") {
		t.Fatal("allowlist")
	}
	if ReasonLabel("spoiler") != "Спойлер" {
		t.Fatal(ReasonLabel("spoiler"))
	}
}

func TestAuthorNoEmail(t *testing.T) {
	if Author("Ник", pgtype.Int8{Int64: 1, Valid: true}) != "Ник" {
		t.Fatal("ник")
	}
	if Author("  ", pgtype.Int8{Int64: 1, Valid: true}) != "Зритель" {
		t.Fatal("без ника не должен быть email")
	}
	if Author("", pgtype.Int8{}) != "Удалённый аккаунт" {
		t.Fatal("удалённый")
	}
}

func TestXSSCleanKeepsText(t *testing.T) {
	s, err := Clean(context.Background(), `<script>alert(1)</script>`)
	if err != nil {
		t.Fatal(err)
	}
	if s != `<script>alert(1)</script>` {
		t.Fatalf("текст должен сохраниться как есть (экранирует шаблон): %q", s)
	}
}
