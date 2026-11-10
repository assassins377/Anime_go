package migtest

import (
	"testing"

	"goanime/internal/db"
)

// TestMediaQueueStatsAsAppRole — агрегаты очереди для /metrics читаются ролью приложения (только SELECT media_jobs).
func TestMediaQueueStatsAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	q := db.New(m.app.DB)
	s, err := q.MediaQueueStats(m.ctx)
	if err != nil || s.Queued != 0 || s.OldestReadySeconds != 0 {
		t.Fatalf("пустая очередь: %+v %v", s, err)
	}
	if _, err := m.cli.ImportSource(m.ctx, cli, m.episode, fakeVideo(t), false, 1<<30); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(m.ctx, `UPDATE media_jobs SET run_after = now() - interval '90 seconds', created_at = now() - interval '90 seconds'`); err != nil {
		t.Fatal(err)
	}
	if s, err = q.MediaQueueStats(m.ctx); err != nil || s.Queued != 1 || s.Processing != 0 || s.OldestReadySeconds < 89 {
		t.Fatalf("очередь: %+v %v", s, err)
	}
	if _, err := m.owner.Exec(m.ctx, `UPDATE media_jobs SET state = 'processing', locked_by = 'w', locked_until = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if s, err = q.MediaQueueStats(m.ctx); err != nil || s.Processing != 1 || s.ExpiredLeases != 1 || s.Queued != 0 {
		t.Fatalf("аренда: %+v %v", s, err)
	}
	if _, err := m.owner.Exec(m.ctx, `UPDATE media_jobs SET state = 'failed', locked_by = NULL, locked_until = NULL, finished_at = now()`); err != nil {
		t.Fatal(err)
	}
	if s, err = q.MediaQueueStats(m.ctx); err != nil || s.FailedLastHour != 1 {
		t.Fatalf("провалы: %+v %v", s, err)
	}
}
