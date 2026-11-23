package migtest

import (
	"errors"
	"testing"

	"goanime/internal/auth"
	"goanime/internal/auth/webauthntest"
)

// Н6 (ADR 0069, миграция 00041): действия anime.delete и episode.delete проходят CHECK таблицы вызовов
// под ролью приложения и подтверждаются ключом; цель другого типа не принимается.
func TestModeratorDeleteActionsAsAppRole(t *testing.T) {
	e := newPKEnv(t, 100)
	tok := e.enroll("owner")
	a := webauthntest.New()
	e.register(tok, "owner", a)
	actor := auth.Actor{IP: "192.0.2.1"}
	params := map[string]any{}
	for _, c := range []struct {
		action, target string
		id             int64
	}{{auth.ActionAnimeDelete, auth.TargetAnime, 11}, {auth.ActionEpisodeDelete, auth.TargetEpisode, 12}} {
		opts, err := e.pk.ConfirmOptions(e.ctx, tok, c.action, c.target, c.id, params, actor)
		if err != nil {
			t.Fatalf("%s options: %v", c.action, err)
		}
		o, _ := webauthntest.ParseOptions(opts)
		if err := e.pk.Confirm(e.ctx, tok, c.action, c.target, c.id, params, a.Get(o.PublicKey.Challenge, pkRP, pkOrigin), actor); err != nil {
			t.Fatalf("%s confirm: %v", c.action, err)
		}
	}
	if _, err := e.pk.ConfirmOptions(e.ctx, tok, auth.ActionAnimeDelete, auth.TargetEpisode, 11, params, actor); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("anime.delete с целью episode должен быть отклонён: %v", err)
	}
	if e.count(`SELECT count(*) FROM admin_audit_log WHERE action = 'auth.action_passkey' AND details->>'action' IN ('anime.delete', 'episode.delete')`) != 2 {
		t.Fatal("нет журнала подтверждений удаления")
	}
}
