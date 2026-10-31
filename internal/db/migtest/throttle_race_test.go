package migtest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/db"
)

// TestLoginThrottleConcurrent: 50 одновременных неверных входов — попытка резервируется атомарно до Argon2id,
// поэтому настоящий хеш проверяется не больше UserLimit раз на имя и не больше IPLimit раз на адрес.
func TestLoginThrottleConcurrent(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	h, err := auth.HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"owner", "nomfa"} {
		if _, err := db.New(mig).CreateAdminUser(ctx, db.CreateAdminUserParams{Username: u, PasswordHash: h}); err != nil {
			t.Fatal(err)
		}
	}
	app, err := pgxpool.New(ctx, asRole(t, url, appRole)+"&pool_max_conns=50")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	var real, all atomic.Int32
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, _ := auth.NewBox(key)
	svc := auth.Service{Q: db.New(app), Box: box, Policy: auth.Policy{UserLimit: 5, IPLimit: 20, MFALimit: 5},
		Verify: func(pw, enc string) (bool, error) {
			all.Add(1)
			if enc == h {
				real.Add(1)
			}
			time.Sleep(20 * time.Millisecond) // окно гонки шире, как у настоящего Argon2id
			return pw == "correct horse battery" && enc == h, nil
		}}
	burst := func(f func(i int) error) (throttled, invalid int) {
		var wg sync.WaitGroup
		var th, inv atomic.Int32
		start := make(chan struct{})
		for i := 0; i < 50; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				err := f(i)
				if errors.Is(err, auth.ErrThrottled) {
					th.Add(1)
				} else if errors.Is(err, auth.ErrInvalid) {
					inv.Add(1)
				} else if err != nil && !errors.Is(err, auth.ErrNoSession) { // после отзыва сессии
					t.Errorf("попытка %d: %v", i, err)
				}
			}(i)
		}
		close(start)
		wg.Wait()
		return int(th.Load()), int(inv.Load())
	}
	// Одно имя, разные адреса: настоящий хеш — не больше 5 раз.
	_, _ = burst(func(i int) error {
		_, err := svc.Login(ctx, "owner", "wrong password!", fmt.Sprintf("198.51.100.%d", i))
		return err
	})
	if n := real.Load(); n > 5 || n == 0 {
		t.Fatalf("по имени проверено %d паролей из 50, лимит 5", n)
	}
	t.Logf("по имени: проверено %d из 50", real.Load())
	// Один адрес, разные имена: проверок Argon2id (включая фиктивные) — не больше 20, остальным 429.
	all.Store(0)
	th, _ := burst(func(i int) error {
		_, err := svc.Login(ctx, fmt.Sprintf("user%02d", i), "wrong password!", "203.0.113.7")
		return err
	})
	if n := all.Load(); n > 20 || th < 30 {
		t.Fatalf("по адресу проверено %d из 50 (лимит 20), отказов 429: %d", n, th)
	}
	t.Logf("по адресу: проверено %d из 50, 429 — %d", all.Load(), th)

	// TOTP: та же схема резервирования — из 50 одновременных неверных кодов проверяется не больше 5.
	tok, err := svc.Login(ctx, "nomfa", "correct horse battery", "192.0.2.10")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.BeginEnroll(ctx, tok); err != nil {
		t.Fatal(err)
	}
	mth, minv := burst(func(int) error {
		_, _, err := svc.CompleteEnroll(ctx, tok, "000000x")
		return err
	})
	if minv > 5 || minv == 0 {
		t.Fatalf("проверено кодов TOTP %d из 50, лимит 5 (429: %d)", minv, mth)
	}
	t.Logf("TOTP: проверено %d из 50, 429 — %d, остальные — сессия уже отозвана", minv, mth)
	if _, err := svc.Session(ctx, tok); !errors.Is(err, auth.ErrNoSession) {
		t.Fatalf("после превышения лимита кодов сессия должна быть отозвана: %v", err)
	}

	// mfa_at без включённого TOTP (ошибка оператора/данных) не даёт повышенной сессии.
	if _, err := mig.Exec(ctx, `DELETE FROM login_throttle`); err != nil {
		t.Fatal(err)
	}
	tok2, err := svc.Login(ctx, "owner", "correct horse battery", "192.0.2.11")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Exec(ctx, `UPDATE admin_sessions SET mfa_at = now() WHERE token_hash = $1`, auth.HashToken(tok2)); err != nil {
		t.Fatal(err)
	}
	if s, err := svc.Session(ctx, tok2); err != nil || s.MFA {
		t.Fatalf("mfa_at без TOTP считается вторым фактором: %+v %v", s, err)
	}
}

// TestEpisodeNeighboursIndex: GetEpisodeNeighbours идёт по частичному индексу, без агрегации.
func TestEpisodeNeighboursIndex(t *testing.T) {
	ctx := context.Background()
	pool := seededPool(t)
	var aid int64
	var num int32
	if err := pool.QueryRow(ctx, `SELECT anime_id, number FROM episodes WHERE status='published' ORDER BY anime_id, number OFFSET 1 LIMIT 1`).Scan(&aid, &num); err != nil {
		t.Fatal(err)
	}
	nb, err := db.New(pool).GetEpisodeNeighbours(ctx, db.GetEpisodeNeighboursParams{AnimeID: aid, Number: num})
	if err != nil {
		t.Fatal(err)
	}
	var wp, wn int32
	if err := pool.QueryRow(ctx, `SELECT COALESCE(max(number) FILTER (WHERE number < $2),0), COALESCE(min(number) FILTER (WHERE number > $2),0)
		FROM episodes WHERE anime_id=$1 AND status='published'`, aid, num).Scan(&wp, &wn); err != nil {
		t.Fatal(err)
	}
	if nb.PrevNumber != wp || nb.NextNumber != wn {
		t.Fatalf("соседи %d/%d, ожидалось %d/%d", nb.PrevNumber, nb.NextNumber, wp, wn)
	}
	if _, err := pool.Exec(ctx, `SET enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../../db/queries/catalog.sql")
	if err != nil {
		t.Fatal(err)
	}
	q := string(src)
	q = q[strings.Index(q, "-- name: GetEpisodeNeighbours :one"):]
	q = q[strings.Index(q, "SELECT"):strings.Index(q, ";")]
	q = strings.NewReplacer("sqlc.arg(anime_id)", "$1", "sqlc.arg(number)", "$2").Replace(q)
	rows, err := pool.Query(ctx, "EXPLAIN "+q, aid, num)
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var l string
		_ = rows.Scan(&l)
		plan.WriteString(l + "\n")
	}
	if !strings.Contains(plan.String(), "episodes_pub_number_idx") || strings.Contains(plan.String(), "Aggregate") {
		t.Fatalf("план без частичного индекса:\n%s", plan.String())
	}
}
