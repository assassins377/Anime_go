package migtest

import (
	"errors"
	"strconv"
	"testing"

	"goanime/internal/manage"
)

// grantRights — подтверждённая бессрочная запись прав на тайтл эпизода m.episode (роль приложения).
func grantRights(t *testing.T, m mediaEnv) int64 {
	t.Helper()
	var aid int64
	if err := m.owner.QueryRow(m.ctx, `SELECT anime_id FROM episodes WHERE id = $1`, m.episode).Scan(&aid); err != nil {
		t.Fatal(err)
	}
	id, err := m.app.CreateRights(m.ctx, manage.Actor{ID: 1, Name: "owner"}, aid, manage.RightsInput{Basis: "own", Holder: "Владелец проекта",
		ContractRef: "исходники", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestContentRightsAsAppRole — ADR 0015: записи прав под goanime_app, переходы состояний, срок, журнал,
// блокировка публикации и просмотра; запись нельзя изменить или удалить в обход переходов.
func TestContentRightsAsAppRole(t *testing.T) {
	m := newMediaEnv(t)
	ctx, svc, who := m.ctx, m.app, manage.Actor{ID: 1, Name: "owner", IP: "127.0.0.1"}
	var aid, other int64
	var num int32
	if err := m.owner.QueryRow(ctx, `SELECT anime_id, number FROM episodes WHERE id = $1`, m.episode).Scan(&aid, &num); err != nil {
		t.Fatal(err)
	}
	if err := m.owner.QueryRow(ctx, `SELECT id FROM anime WHERE id <> $1 ORDER BY id LIMIT 1`, aid).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if _, err := m.owner.Exec(ctx, `UPDATE episodes SET status = 'draft', published_at = NULL WHERE id = $1`, m.episode); err != nil {
		t.Fatal(err)
	}
	ok := func() bool {
		var v bool
		if err := m.owner.QueryRow(ctx, `SELECT episode_rights_ok($1)`, m.episode).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	base := manage.RightsInput{Basis: "licensed", Holder: "Студия", ContractRef: "Договор №1", Territories: "ru, kz", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "pending"}

	// Валидация: allowlist основания/состояния/способов, территории, даты.
	for name, in := range map[string]manage.RightsInput{
		"basis": {Basis: "stolen", Holder: "x", ContractRef: "x", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"},
		"state": {Basis: "own", Holder: "x", ContractRef: "x", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "revoked"},
		"terr":  {Basis: "own", Holder: "x", ContractRef: "x", Territories: "Russia", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"},
		"uses":  {Basis: "own", Holder: "x", ContractRef: "x", Territories: "WW", Uses: []string{"stream", "admin"}, ValidFrom: "2020-01-01", State: "approved"},
		"dates": {Basis: "own", Holder: "x", ContractRef: "x", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2021-01-01", ValidUntil: "2020-01-01", State: "approved"},
		"ep":    {Episode: "9999", Basis: "own", Holder: "x", ContractRef: "x", Territories: "WW", Uses: []string{"stream"}, ValidFrom: "2020-01-01", State: "approved"},
	} {
		var bad manage.Invalid
		if _, err := svc.CreateRights(ctx, who, aid, in); !errors.As(err, &bad) {
			t.Fatalf("%s: ожидалась ошибка поля, есть %v", name, err)
		}
	}

	// pending не даёт прав; подтверждение — даёт; публикация проходит.
	rid, err := svc.CreateRights(ctx, who, aid, base)
	if err != nil {
		t.Fatal(err)
	}
	if ok() {
		t.Fatal("pending даёт права")
	}
	if err := svc.SetEpisodePublished(ctx, who, m.episode, true); !errors.Is(err, manage.ErrNoRights) {
		t.Fatalf("публикация при pending: %v", err)
	}
	if got, err := svc.SetRightsState(ctx, who, rid, manage.RightsApprove, ""); err != nil || got != aid {
		t.Fatalf("подтверждение: %d %v", got, err)
	}
	if _, err := svc.SetRightsState(ctx, who, rid, manage.RightsApprove, ""); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("повторное подтверждение: %v", err)
	}
	if !ok() {
		t.Fatal("approved не даёт прав")
	}
	if err := svc.SetEpisodePublished(ctx, who, m.episode, true); err != nil {
		t.Fatal(err)
	}
	// Права другого тайтла не покрывают этот эпизод; эпизод чужого тайтла в записи — отказ БД.
	if _, err := m.owner.Exec(ctx, `INSERT INTO content_rights (anime_id, episode_id, basis, holder, contract_ref, territories, valid_from, state)
		VALUES ($1, $2, 'own', 'x', 'x', 'WW', '2020-01-01', 'approved')`, other, m.episode); err == nil {
		t.Fatal("запись прав на эпизод чужого тайтла принята")
	}

	// Отзыв: без причины — отказ; с причиной — права закрыты сразу.
	var bad manage.Invalid
	if _, err := svc.SetRightsState(ctx, who, rid, manage.RightsRevoke, ""); !errors.As(err, &bad) {
		t.Fatalf("отзыв без причины: %v", err)
	}
	if _, err := svc.SetRightsState(ctx, who, rid, manage.RightsRevoke, "жалоба правообладателя"); err != nil {
		t.Fatal(err)
	}
	if ok() {
		t.Fatal("отозванная запись даёт права")
	}
	if _, err := svc.SetRightsState(ctx, who, rid, manage.RightsApprove, ""); !errors.Is(err, manage.ErrNoChange) {
		t.Fatalf("отозванную подтвердили снова: %v", err)
	}

	// Срок: истёкшая и будущая запись не действуют; запись на эпизод по номеру — действует.
	exp := base
	exp.State, exp.ValidFrom, exp.ValidUntil = "approved", "2020-01-01", "2021-01-01"
	if _, err := svc.CreateRights(ctx, who, aid, exp); err != nil {
		t.Fatal(err)
	}
	fut := base
	fut.State, fut.ValidFrom = "approved", "2199-01-01"
	if _, err := svc.CreateRights(ctx, who, aid, fut); err != nil {
		t.Fatal(err)
	}
	if ok() {
		t.Fatal("истёкшая или будущая запись даёт права")
	}
	rows, err := svc.Rights(ctx, aid)
	if err != nil || len(rows) != 3 || !rows[0].NotYet || !rows[1].Expired {
		t.Fatalf("список прав: %+v %v", rows, err)
	}
	epIn := manage.RightsInput{Episode: strconv.Itoa(int(num)), Basis: "own", Holder: "Автор", ContractRef: "исходники", Territories: "WW", Uses: []string{"stream", "promo"}, ValidFrom: "2020-01-01", State: "approved"}
	if _, err := svc.CreateRights(ctx, who, aid, epIn); err != nil {
		t.Fatal(err)
	}
	if !ok() {
		t.Fatal("запись на эпизод не даёт прав")
	}

	// Рантайм не может править поля записи или удалять её.
	for _, q := range []string{`UPDATE content_rights SET valid_until = NULL`, `UPDATE content_rights SET holder = 'x'`, `DELETE FROM content_rights`, `TRUNCATE content_rights`} {
		if _, err := svc.DB.Exec(ctx, q); err == nil {
			t.Fatalf("goanime_app выполнил %q", q)
		}
	}
	// Журнал: каждое изменение записано.
	var n int
	if err := m.owner.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE object_type = 'content_rights'`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("записей журнала по правам: %d %v", n, err)
	}
}
