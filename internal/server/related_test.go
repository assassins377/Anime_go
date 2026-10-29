package server

import (
	"net/http"
	"strings"
	"testing"
)

func TestTitleRelatedAndStatus(t *testing.T) {
	b := req(t, deps(), http.MethodGet, "/anime/lantern").Body.String()
	for _, w := range []string{"<dt>Статус</dt>", `<span class="status status--ongoing">Выходит</span>`, `<span class="status status--announced">Анонсировано</span>`, "Связанное", `href="/anime/lantern-2"`, "Сиквел", "2022", "Анонсировано", "Фонарь 2 &lt;i&gt;"} {
		if !strings.Contains(b, w) {
			t.Errorf("нет %q", w)
		}
	}
	solo := req(t, deps(), http.MethodGet, "/anime/solo")
	if solo.Code != http.StatusOK {
		t.Fatalf("solo: %d", solo.Code)
	}
	if s := solo.Body.String(); strings.Contains(s, "Связанное") || strings.Contains(s, "<dt>Статус</dt>") {
		t.Error("пустые «Связанное»/«Статус» должны быть скрыты")
	}
}
