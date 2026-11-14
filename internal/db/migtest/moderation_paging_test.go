package migtest

import (
	"context"
	"strconv"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/moderation"
)

func TestModerationQueueKeysetPaging(t *testing.T) {
	ctx := context.Background()
	u := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, u, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	if _, err := mig.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatal(err)
	}
	app, err := pgxpool.New(ctx, asRole(t, u, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	hash := "$argon2id$v=19$m=1,t=1,p=1$YWFhYWFhYWE$YWFhYWFhYWFhYWFhYWFhYWFhYWE"
	var uid int64
	if err := mig.QueryRow(ctx, `INSERT INTO viewer_users (email, password_hash, email_confirmed_at, nickname)
		VALUES ('page-a@example.com', $1, now(), 'Пагина') RETURNING id`, hash).Scan(&uid); err != nil {
		t.Fatal(err)
	}

	// Жалобы: без FK на цель. Пять открытых и одна разобранная (не должна попасть в open).
	for i := 1; i <= 5; i++ {
		if _, err := mig.Exec(ctx, `INSERT INTO comment_reports (target_kind, target_id, reason, status)
			VALUES ('episode_comment', $1, 'spam', 'open')`, i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mig.Exec(ctx, `INSERT INTO comment_reports (target_kind, target_id, reason, status, handled_at)
		VALUES ('episode_comment', 99, 'spam', 'resolved', now())`); err != nil {
		t.Fatal(err)
	}

	var epID int64
	if err := mig.QueryRow(ctx, `SELECT e.id FROM episodes e JOIN anime a ON a.id = e.anime_id
		WHERE a.status = 'published' AND e.status = 'published' ORDER BY e.id LIMIT 1`).Scan(&epID); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := mig.Exec(ctx, `INSERT INTO episode_comments (episode_id, viewer_id, body)
			VALUES ($1, $2, $3)`, epID, uid, "комментарий к серии "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := mig.Exec(ctx, `INSERT INTO articles (slug, title, lead, body, status, published_at)
		VALUES ('page-art', 'Статья для страниц', '', 'Достаточно длинный текст статьи.', 'published', now())`); err != nil {
		t.Fatal(err)
	}
	var artID int64
	if err := mig.QueryRow(ctx, `SELECT id FROM articles WHERE slug = 'page-art'`).Scan(&artID); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := mig.Exec(ctx, `INSERT INTO article_comments (article_id, viewer_id, body)
			VALUES ($1, $2, $3)`, artID, uid, "комментарий к статье "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}

	// Санкции и апелляции: 5 действующих + 1 снятая (не в only_active).
	for i := 1; i <= 5; i++ {
		var sid int64
		if err := mig.QueryRow(ctx, `INSERT INTO viewer_sanctions (viewer_id, kind, reason)
			VALUES ($1, 'comments', $2) RETURNING id`, uid, "причина санкции "+strconv.Itoa(i)).Scan(&sid); err != nil {
			t.Fatal(err)
		}
		if _, err := mig.Exec(ctx, `INSERT INTO sanction_appeals (sanction_id, viewer_id, body)
			VALUES ($1, $2, $3)`, sid, uid, "прошу пересмотреть решение "+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	var revokedID int64
	if err := mig.QueryRow(ctx, `INSERT INTO viewer_sanctions (viewer_id, kind, reason, revoked_at)
		VALUES ($1, 'comments', 'снятая санкция ок', now()) RETURNING id`, uid).Scan(&revokedID); err != nil {
		t.Fatal(err)
	}

	q := db.New(app)
	assertWindow := func(t *testing.T, name string, all, page1, page2, back []int64) {
		t.Helper()
		if len(all) != 5 {
			t.Fatalf("%s: полный список %d, хотели 5", name, len(all))
		}
		if !idsEq(page1, all[:2]) {
			t.Errorf("%s page1=%v, хотели %v", name, page1, all[:2])
		}
		if !idsEq(page2, all[2:4]) {
			t.Errorf("%s page2=%v, хотели %v", name, page2, all[2:4])
		}
		// after = newest id of page2 (page2[0]), SQL ASC → [all[1], all[0]]
		if !idsEq(back, []int64{all[1], all[0]}) {
			t.Errorf("%s after ASC=%v, хотели [%d %d]", name, back, all[1], all[0])
		}
	}

	allRep, err := q.ListCommentReports(ctx, db.ListCommentReportsParams{Status: "open", Lim: 20})
	if err != nil {
		t.Fatal(err)
	}
	p1, err := q.ListCommentReports(ctx, db.ListCommentReportsParams{Status: "open", Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := q.ListCommentReports(ctx, db.ListCommentReportsParams{Status: "open", Before: p1[len(p1)-1].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	back, err := q.ListCommentReports(ctx, db.ListCommentReportsParams{Status: "open", After: p2[0].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertWindow(t, "reports", idsOf(allRep, func(r db.ListCommentReportsRow) int64 { return r.ID }),
		idsOf(p1, func(r db.ListCommentReportsRow) int64 { return r.ID }),
		idsOf(p2, func(r db.ListCommentReportsRow) int64 { return r.ID }),
		idsOf(back, func(r db.ListCommentReportsRow) int64 { return r.ID }))
	for _, r := range allRep {
		if r.Status != "open" {
			t.Errorf("в open попала жалоба status=%s id=%d", r.Status, r.ID)
		}
	}

	allEp, err := q.AdminListEpisodeComments(ctx, db.AdminListEpisodeCommentsParams{Lim: 20})
	if err != nil {
		t.Fatal(err)
	}
	ep1, err := q.AdminListEpisodeComments(ctx, db.AdminListEpisodeCommentsParams{Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	ep2, err := q.AdminListEpisodeComments(ctx, db.AdminListEpisodeCommentsParams{Before: ep1[len(ep1)-1].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	epBack, err := q.AdminListEpisodeComments(ctx, db.AdminListEpisodeCommentsParams{After: ep2[0].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertWindow(t, "episode-comments", idsOf(allEp, func(r db.AdminListEpisodeCommentsRow) int64 { return r.ID }),
		idsOf(ep1, func(r db.AdminListEpisodeCommentsRow) int64 { return r.ID }),
		idsOf(ep2, func(r db.AdminListEpisodeCommentsRow) int64 { return r.ID }),
		idsOf(epBack, func(r db.AdminListEpisodeCommentsRow) int64 { return r.ID }))

	allArt, err := q.AdminListArticleComments(ctx, db.AdminListArticleCommentsParams{Lim: 20})
	if err != nil {
		t.Fatal(err)
	}
	art1, err := q.AdminListArticleComments(ctx, db.AdminListArticleCommentsParams{Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	art2, err := q.AdminListArticleComments(ctx, db.AdminListArticleCommentsParams{Before: art1[len(art1)-1].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	artBack, err := q.AdminListArticleComments(ctx, db.AdminListArticleCommentsParams{After: art2[0].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertWindow(t, "article-comments", idsOf(allArt, func(r db.AdminListArticleCommentsRow) int64 { return r.ID }),
		idsOf(art1, func(r db.AdminListArticleCommentsRow) int64 { return r.ID }),
		idsOf(art2, func(r db.AdminListArticleCommentsRow) int64 { return r.ID }),
		idsOf(artBack, func(r db.AdminListArticleCommentsRow) int64 { return r.ID }))

	allSan, err := q.ListViewerSanctions(ctx, db.ListViewerSanctionsParams{OnlyActive: true, Lim: 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range allSan {
		if r.ID == revokedID {
			t.Fatalf("снятая санкция %d в only_active", revokedID)
		}
	}
	san1, err := q.ListViewerSanctions(ctx, db.ListViewerSanctionsParams{OnlyActive: true, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	san2, err := q.ListViewerSanctions(ctx, db.ListViewerSanctionsParams{OnlyActive: true, Before: san1[len(san1)-1].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	sanBack, err := q.ListViewerSanctions(ctx, db.ListViewerSanctionsParams{OnlyActive: true, After: san2[0].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertWindow(t, "sanctions", idsOf(allSan, func(r db.ListViewerSanctionsRow) int64 { return r.ID }),
		idsOf(san1, func(r db.ListViewerSanctionsRow) int64 { return r.ID }),
		idsOf(san2, func(r db.ListViewerSanctionsRow) int64 { return r.ID }),
		idsOf(sanBack, func(r db.ListViewerSanctionsRow) int64 { return r.ID }))

	allAp, err := q.ListSanctionAppeals(ctx, db.ListSanctionAppealsParams{Status: "open", Lim: 20})
	if err != nil {
		t.Fatal(err)
	}
	ap1, err := q.ListSanctionAppeals(ctx, db.ListSanctionAppealsParams{Status: "open", Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	ap2, err := q.ListSanctionAppeals(ctx, db.ListSanctionAppealsParams{Status: "open", Before: ap1[len(ap1)-1].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	apBack, err := q.ListSanctionAppeals(ctx, db.ListSanctionAppealsParams{Status: "open", After: ap2[0].ID, Lim: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertWindow(t, "appeals", idsOf(allAp, func(r db.ListSanctionAppealsRow) int64 { return r.ID }),
		idsOf(ap1, func(r db.ListSanctionAppealsRow) int64 { return r.ID }),
		idsOf(ap2, func(r db.ListSanctionAppealsRow) int64 { return r.ID }),
		idsOf(apBack, func(r db.ListSanctionAppealsRow) int64 { return r.ID }))

	// Сервис разворачивает after и режет страницу по PageSize.
	for i := 6; i <= manage.PageSize+1; i++ {
		if _, err := mig.Exec(ctx, `INSERT INTO comment_reports (target_kind, target_id, reason, status)
			VALUES ('episode_comment', $1, 'spam', 'open')`, 100+i); err != nil {
			t.Fatal(err)
		}
	}
	ms := moderation.Service{DB: app}
	first, err := ms.ListReports(ctx, "open", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != manage.PageSize {
		t.Fatalf("сервис первая страница: %d, хотели %d", len(first), manage.PageSize)
	}
	second, err := ms.ListReports(ctx, "open", first[len(first)-1].ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) == 0 || second[0].ID >= first[len(first)-1].ID {
		t.Fatalf("вторая страница не старше первой: first_last=%d second=%v", first[len(first)-1].ID, idsOf(second, func(r db.ListCommentReportsRow) int64 { return r.ID }))
	}
	backSvc, err := ms.ListReports(ctx, "open", 0, second[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !idsEq(idsOf(backSvc, func(r db.ListCommentReportsRow) int64 { return r.ID }),
		idsOf(first, func(r db.ListCommentReportsRow) int64 { return r.ID })) {
		t.Errorf("сервис after должен вернуть первую страницу (DESC): got %v", idsOf(backSvc, func(r db.ListCommentReportsRow) int64 { return r.ID }))
	}
}

func idsOf[T any](rows []T, id func(T) int64) []int64 {
	out := make([]int64, len(rows))
	for i, r := range rows {
		out[i] = id(r)
	}
	return out
}

func idsEq(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
