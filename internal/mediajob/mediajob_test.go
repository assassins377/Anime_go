package mediajob

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestBackoff(t *testing.T) {
	for attempt, want := range map[int]time.Duration{1: 30 * time.Second, 2: 2 * time.Minute, 3: 8 * time.Minute, 5: 2 * time.Hour / 2, 20: time.Hour} {
		if got := Backoff(attempt); got != want {
			t.Errorf("Backoff(%d) = %v, ожидалось %v", attempt, got, want)
		}
	}
}

func TestSafeErrorHidesDetails(t *testing.T) {
	if s := SafeError(fmt.Errorf("open /opt/anime_go/media/sources/abc: %w", errors.New("permission denied"))); strings.Contains(s, "/opt") {
		t.Errorf("путь попал в last_error: %q", s)
	}
	if s := SafeError(Permanent{Msg: "нет видеопотока"}); s != "нет видеопотока" {
		t.Errorf("Permanent: %q", s)
	}
	if s := SafeError(fmt.Errorf("ffmpeg: %w", context.DeadlineExceeded)); s != "превышено время обработки" {
		t.Errorf("таймаут: %q", s)
	}
	if s := SafeError(Permanent{Msg: strings.Repeat("я", 600)}); len([]rune(s)) != 500 {
		t.Errorf("длина: %d", len([]rune(s)))
	}
}
