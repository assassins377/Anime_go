package manage

import (
	"context"
	"errors"
	"testing"
)

// Выключатель публикации (ADR 0020) срабатывает до обращения к БД: DB не нужна и не трогается.
func TestPublishOffBlocksOnlyPublish(t *testing.T) {
	s := Service{PublishOff: true}
	ctx, a := context.Background(), Actor{Name: "owner"}
	if err := s.SetAnimePublished(ctx, a, 1, true); !errors.Is(err, ErrPublishOff) {
		t.Fatalf("тайтл: %v", err)
	}
	if err := s.SetEpisodePublished(ctx, a, 1, true); !errors.Is(err, ErrPublishOff) {
		t.Fatalf("эпизод: %v", err)
	}
}
