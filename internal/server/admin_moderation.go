package server

// Очереди модерации: комментарии к сериям, жалобы, санкции, апелляции (L4, флаг moderation; ADR 0036).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/catalog"
	"goanime/internal/comment"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/moderation"
	"goanime/web/templates"
	"goanime/web/view"
)

// Moderator — очереди и санкции (реализует moderation.Service).
type Moderator interface {
	Active(ctx context.Context, viewerID int64) ([]view.SanctionNotice, error)
	Has(ctx context.Context, viewerID int64, kind string) (bool, error)
	LoginBlock(ctx context.Context, viewerID int64) (reason string, until time.Time, ok bool, err error)
	Issue(ctx context.Context, a manage.Actor, viewerID int64, kind, reason string, until *time.Time) (int64, error)
	Revoke(ctx context.Context, a manage.Actor, id int64, why string) error
	ListSanctions(ctx context.Context, viewerID int64, onlyActive bool, before, after int64) ([]db.ListViewerSanctionsRow, error)
	Sanction(ctx context.Context, id int64) (db.GetViewerSanctionRow, error)
	ViewerCard(ctx context.Context, id int64) (db.GetViewerModerationCardRow, error)
	Appeal(ctx context.Context, viewerID, sanctionID int64, body string) (int64, error)
	ListAppeals(ctx context.Context, status string, before, after int64) ([]db.ListSanctionAppealsRow, error)
	AppealByID(ctx context.Context, id int64) (db.GetSanctionAppealRow, error)
	DecideAppeal(ctx context.Context, a manage.Actor, role string, appealID int64, approve bool, note string) error
	ListReports(ctx context.Context, status string, before, after int64) ([]db.ListCommentReportsRow, error)
	Report(ctx context.Context, id int64) (db.GetCommentReportRow, error)
	HandleReport(ctx context.Context, a manage.Actor, id int64, resolve bool, note string) error
	HideEpisodeComment(ctx context.Context, a manage.Actor, id int64) error
	UnhideEpisodeComment(ctx context.Context, a manage.Actor, id int64) error
	DeleteEpisodeComment(ctx context.Context, a manage.Actor, id int64) error
	ListEpisodeComments(ctx context.Context, filter string, before, after int64) ([]db.AdminListEpisodeCommentsRow, error)
}

func registerAdminModeration(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error), notFound func(error) error,
	redirect func(*echo.Context, string, string, string) error,
	reauth func(*echo.Context, string) (bool, error),
	bar func(*echo.Context, auth.Session, string) view.AdminBar, page func(string) view.Page) {
	m := k.d.Moderation
	if m == nil {
		return
	}
	moderationOn := k.d.Flags.Enabled("moderation")
	episodeOn := k.d.Flags.Enabled("episode_comments")

	if episodeOn {
		e.GET("/admin/episode-comments", h(func(c *echo.Context, s auth.Session) error {
			ctx, cancel := k.timeout(c)
			defer cancel()
			filter := c.QueryParam("filter")
			before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			rows, err := m.ListEpisodeComments(ctx, filter, before, after)
			if err != nil {
				return err
			}
			pg := view.AdminComments{Bar: bar(c, s, "episode-comments"), Filter: filter, Notice: adminNotices[c.QueryParam("ok")]}
			for _, r := range rows {
				pg.Items = append(pg.Items, view.AdminCommentRow{
					ID: r.ID, ParentID: r.ParentID.Int64, Author: comment.Author(r.Nickname, r.ViewerID),
					Body: r.Body, Date: comment.FormatDate(r.CreatedAt.Time),
					Hidden: r.HiddenAt.Valid, Deleted: r.DeletedAt.Valid,
					URL:   fmt.Sprintf("/anime/%s/episodes/%d", r.AnimeSlug, r.EpisodeNumber),
					Title: fmt.Sprintf("%s, серия %d", r.AnimeTitle, r.EpisodeNumber),
				})
			}
			if len(rows) > 0 {
				q := url.Values{}
				if filter != "" {
					q.Set("filter", filter)
				}
				pg.Prev, pg.Next = queuePager("/admin/episode-comments", q, len(rows), rows[0].ID, rows[len(rows)-1].ID, before, after)
			}
			return render(c, http.StatusOK, templates.AdminEpisodeComments(page("Комментарии к сериям"), pg))
		}), k.mw...)
		commentAct := func(path, ok string, fn func(context.Context, manage.Actor, int64) error) {
			e.POST(path, h(func(c *echo.Context, s auth.Session) error {
				cid, err := id(c, "id")
				if err != nil {
					return err
				}
				ctx, cancel := k.timeout(c)
				defer cancel()
				err = fn(ctx, k.actor(c, s), cid)
				if errors.Is(err, moderation.ErrNotFound) || errors.Is(err, moderation.ErrNoChange) {
					return redirect(c, "/admin/episode-comments", "ok", "nochange")
				}
				if err != nil {
					return err
				}
				return redirect(c, "/admin/episode-comments", "ok", ok)
			}), k.mw...)
		}
		commentAct("/admin/episode-comments/:id/hide", "comment_hidden", m.HideEpisodeComment)
		commentAct("/admin/episode-comments/:id/unhide", "comment_shown", m.UnhideEpisodeComment)
		commentAct("/admin/episode-comments/:id/delete", "comment_deleted", m.DeleteEpisodeComment)
	}

	if !moderationOn {
		return
	}

	e.GET("/admin/reports", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		status := queueListStatus(c.QueryParam("status"), "open")
		before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		rows, err := m.ListReports(ctx, status, before, after)
		if err != nil {
			return err
		}
		pg := view.AdminReports{Bar: bar(c, s, "reports"), Status: status, Notice: adminNotices[c.QueryParam("ok")]}
		for _, r := range rows {
			pg.Items = append(pg.Items, reportView(r.ID, r.TargetID, r.ReporterID, r.AuthorID, r.TargetKind, r.Reason, r.Details, r.Status, r.AuthorName, r.ReporterName, r.HandlerName, r.Body, r.CreatedAt, r.HandledAt, r.EpisodeSlug, r.ArticleSlug, r.AnimeTitle, r.ArticleTitle, r.EpisodeNumber, r.Note))
		}
		if len(rows) > 0 {
			q := url.Values{}
			if status == "" {
				q.Set("status", "all")
			} else {
				q.Set("status", status)
			}
			pg.Prev, pg.Next = queuePager("/admin/reports", q, len(rows), rows[0].ID, rows[len(rows)-1].ID, before, after)
		}
		return render(c, http.StatusOK, templates.AdminReports(page("Жалобы"), pg))
	}), k.mw...)

	showReport := func(c *echo.Context, s auth.Session, code int, note, errMsg string) error {
		rid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := m.Report(ctx, rid)
		if errors.Is(err, moderation.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		item := reportView(r.ID, r.TargetID, r.ReporterID, r.AuthorID, r.TargetKind, r.Reason, r.Details, r.Status, r.AuthorName, r.ReporterName, r.HandlerName, r.Body, r.CreatedAt, r.HandledAt, r.EpisodeSlug, r.ArticleSlug, r.AnimeTitle, r.ArticleTitle, r.EpisodeNumber, r.Note)
		return render(c, code, templates.AdminReport(page("Жалоба"), view.AdminReport{Bar: bar(c, s, "reports"), Item: item, Body: r.Body, Error: errMsg, Note: note}))
	}
	e.GET("/admin/reports/:id", h(func(c *echo.Context, s auth.Session) error {
		return showReport(c, s, http.StatusOK, "", "")
	}), k.mw...)
	handleRep := func(path string, resolve bool, ok string) {
		e.POST(path, h(func(c *echo.Context, s auth.Session) error {
			rid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			note := c.FormValue("note")
			err = m.HandleReport(ctx, k.actor(c, s), rid, resolve, note)
			var inv comment.Invalid
			if errors.As(err, &inv) {
				return showReport(c, s, http.StatusUnprocessableEntity, note, firstErr(inv))
			}
			if errors.Is(err, moderation.ErrNotFound) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			if errors.Is(err, moderation.ErrNoChange) {
				return redirect(c, "/admin/reports", "ok", "nochange")
			}
			if err != nil {
				return err
			}
			return redirect(c, "/admin/reports", "ok", ok)
		}), k.mw...)
	}
	handleRep("/admin/reports/:id/resolve", true, "report_resolved")
	handleRep("/admin/reports/:id/reject", false, "report_rejected")

	e.GET("/admin/sanctions", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		var viewerID int64
		if v := c.QueryParam("viewer"); v != "" {
			n, ok := catalog.ParseIntStrict(v, 1, 1<<31-1)
			if ok {
				viewerID = int64(n)
			}
		}
		only := c.QueryParam("active") != "0"
		before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		rows, err := m.ListSanctions(ctx, viewerID, only, before, after)
		if err != nil {
			return err
		}
		pg := view.AdminSanctions{Bar: bar(c, s, "sanctions"), ViewerID: viewerID, Active: only, Notice: adminNotices[c.QueryParam("ok")]}
		for _, r := range rows {
			pg.Items = append(pg.Items, listSanctionRow(r))
		}
		if len(rows) > 0 {
			q := url.Values{}
			if viewerID > 0 {
				q.Set("viewer", strconv.FormatInt(viewerID, 10))
			}
			if !only {
				q.Set("active", "0")
			}
			pg.Prev, pg.Next = queuePager("/admin/sanctions", q, len(rows), rows[0].ID, rows[len(rows)-1].ID, before, after)
		}
		return render(c, http.StatusOK, templates.AdminSanctions(page("Санкции"), pg))
	}), k.mw...)

	e.GET("/admin/sanctions/new", h(func(c *echo.Context, s auth.Session) error {
		vid, _ := catalog.ParseIntStrict(c.QueryParam("viewer"), 1, 1<<31-1)
		f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), ViewerID: int64(vid), NeedCode: true}
		if vid > 0 {
			ctx, cancel := k.timeout(c)
			defer cancel()
			card, err := m.ViewerCard(ctx, int64(vid))
			if err == nil {
				f.Nickname = comment.Author(card.Nickname, pgtype.Int8{Int64: card.ID, Valid: true})
			} else if errors.Is(err, moderation.ErrNotFound) {
				f.Error = "Зритель не найден."
			} else if err != nil {
				return err
			}
		}
		return render(c, http.StatusOK, templates.AdminSanctionNew(page("Новая санкция"), f))
	}), k.mw...)

	e.POST("/admin/sanctions", h(func(c *echo.Context, s auth.Session) error {
		vid, _ := catalog.ParseIntStrict(c.FormValue("viewer_id"), 1, 1<<31-1)
		kind, reason := c.FormValue("kind"), c.FormValue("reason")
		perm := c.FormValue("permanent") != ""
		needTOTP := perm || kind == moderation.KindLogin
		if needTOTP {
			if ok, err := reauth(c, "/admin/sanctions/new?viewer="+strconv.Itoa(vid)); !ok {
				return err
			}
		}
		var until *time.Time
		if !perm {
			days, ok := catalog.ParseIntStrict(c.FormValue("days"), 1, 3650)
			if !ok {
				f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), ViewerID: int64(vid), Kind: kind, Reason: reason, Days: c.FormValue("days"), NeedCode: needTOTP,
					Errors: map[string]string{"until": "Укажите срок в днях или отметьте «бессрочно»."}}
				if vid > 0 {
					ctx, cancel := k.timeout(c)
					defer cancel()
					if card, err := m.ViewerCard(ctx, int64(vid)); err == nil {
						f.Nickname = comment.Author(card.Nickname, pgtype.Int8{Int64: card.ID, Valid: true})
					}
				}
				return render(c, http.StatusUnprocessableEntity, templates.AdminSanctionNew(page("Новая санкция"), f))
			}
			t := time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour)
			until = &t
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		sid, err := m.Issue(ctx, k.actor(c, s), int64(vid), kind, reason, until)
		var inv comment.Invalid
		if errors.As(err, &inv) {
			f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), ViewerID: int64(vid), Kind: kind, Reason: reason, Days: c.FormValue("days"), Permanent: perm, NeedCode: needTOTP, Errors: inv}
			if vid > 0 {
				if card, cerr := m.ViewerCard(ctx, int64(vid)); cerr == nil {
					f.Nickname = comment.Author(card.Nickname, pgtype.Int8{Int64: card.ID, Valid: true})
				}
			}
			return render(c, http.StatusUnprocessableEntity, templates.AdminSanctionNew(page("Новая санкция"), f))
		}
		if errors.Is(err, moderation.ErrNotFound) {
			f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), ViewerID: int64(vid), Kind: kind, Reason: reason, NeedCode: needTOTP, Error: "Зритель не найден."}
			return render(c, http.StatusNotFound, templates.AdminSanctionNew(page("Новая санкция"), f))
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/sanctions/%d", sid), "ok", "sanction_issued")
	}), k.mw...)

	e.GET("/admin/sanctions/:id", h(func(c *echo.Context, s auth.Session) error {
		sid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := m.Sanction(ctx, sid)
		if errors.Is(err, moderation.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), Item: getSanctionRow(r), Notice: adminNotices[c.QueryParam("ok")]}
		return render(c, http.StatusOK, templates.AdminSanction(page("Санкция"), f))
	}), k.mw...)

	e.POST("/admin/sanctions/:id/revoke", h(func(c *echo.Context, s auth.Session) error {
		sid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = m.Revoke(ctx, k.actor(c, s), sid, c.FormValue("note"))
		var inv comment.Invalid
		if errors.As(err, &inv) {
			r, gerr := m.Sanction(ctx, sid)
			if gerr != nil {
				return gerr
			}
			f := view.AdminSanctionForm{Bar: bar(c, s, "sanctions"), Item: getSanctionRow(r), Error: firstErr(inv)}
			return render(c, http.StatusUnprocessableEntity, templates.AdminSanction(page("Санкция"), f))
		}
		if errors.Is(err, moderation.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if errors.Is(err, moderation.ErrNoChange) {
			return redirect(c, fmt.Sprintf("/admin/sanctions/%d", sid), "ok", "nochange")
		}
		if err != nil {
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/sanctions/%d", sid), "ok", "sanction_revoked")
	}), k.mw...)

	e.GET("/admin/appeals", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		status := queueListStatus(c.QueryParam("status"), "open")
		before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		rows, err := m.ListAppeals(ctx, status, before, after)
		if err != nil {
			return err
		}
		pg := view.AdminAppeals{Bar: bar(c, s, "appeals"), Status: status, Notice: adminNotices[c.QueryParam("ok")]}
		for _, r := range rows {
			pg.Items = append(pg.Items, listAppealRow(r))
		}
		if len(rows) > 0 {
			q := url.Values{}
			if status == "" {
				q.Set("status", "all")
			} else {
				q.Set("status", status)
			}
			pg.Prev, pg.Next = queuePager("/admin/appeals", q, len(rows), rows[0].ID, rows[len(rows)-1].ID, before, after)
		}
		return render(c, http.StatusOK, templates.AdminAppeals(page("Апелляции"), pg))
	}), k.mw...)

	showAppeal := func(c *echo.Context, s auth.Session, code int, note, errMsg string) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := m.AppealByID(ctx, aid)
		if errors.Is(err, moderation.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		return render(c, code, templates.AdminAppeal(page("Апелляция"), view.AdminAppeal{Bar: bar(c, s, "appeals"), Item: getAppealRow(r), Error: errMsg, Note: note}))
	}
	e.GET("/admin/appeals/:id", h(func(c *echo.Context, s auth.Session) error {
		return showAppeal(c, s, http.StatusOK, "", "")
	}), k.mw...)
	decide := func(path string, approve bool, ok string) {
		e.POST(path, h(func(c *echo.Context, s auth.Session) error {
			aid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			note := c.FormValue("note")
			err = m.DecideAppeal(ctx, k.actor(c, s), s.Role, aid, approve, note)
			switch {
			case errors.Is(err, moderation.ErrSelfAppeal):
				return showAppeal(c, s, http.StatusForbidden, note, "Нельзя разбирать апелляцию на свою санкцию.")
			case errors.Is(err, moderation.ErrNotFound):
				return echo.NewHTTPError(http.StatusNotFound, "")
			case errors.Is(err, moderation.ErrNoChange):
				return redirect(c, "/admin/appeals", "ok", "nochange")
			}
			var inv comment.Invalid
			if errors.As(err, &inv) {
				return showAppeal(c, s, http.StatusUnprocessableEntity, note, firstErr(inv))
			}
			if err != nil {
				return err
			}
			return redirect(c, "/admin/appeals", "ok", ok)
		}), k.mw...)
	}
	decide("/admin/appeals/:id/approve", true, "appeal_approved")
	decide("/admin/appeals/:id/reject", false, "appeal_rejected")
}

func kindLabel(k string) string {
	switch k {
	case "episode_comment":
		return "Комментарий к серии"
	case "article_comment":
		return "Комментарий к статье"
	default:
		return k
	}
}

func formatTS(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return comment.FormatDate(t.Time)
}

func firstErr(m map[string]string) string {
	for _, v := range m {
		if v != "" {
			return v
		}
	}
	return ""
}

func reportView(id, targetID int64, reporterID, authorID pgtype.Int8, kind, reason, details, status, authorName, reporterName, handler, _ string, created, handled pgtype.Timestamptz, epSlug, artSlug, animeTitle, artTitle string, epNum int32, note string) view.AdminReportRow {
	row := view.AdminReportRow{
		ID: id, TargetID: targetID, ReporterID: reporterID.Int64, AuthorID: authorID.Int64, Kind: kind, Reason: reason, Details: details,
		Status: status, Author: comment.Author(authorName, authorID), Reporter: comment.Author(reporterName, reporterID),
		At: formatTS(created), Handled: formatTS(handled), Handler: handler, Note: note,
		KindLabel: kindLabel(kind), ReasonLabel: comment.ReasonLabel(reason),
	}
	// Body is not on AdminReportRow — it's on AdminReport. Keep target fields only.
	if kind == "episode_comment" && epSlug != "" {
		row.TargetURL = fmt.Sprintf("/anime/%s/episodes/%d", epSlug, epNum)
		if animeTitle != "" {
			row.TargetTitle = fmt.Sprintf("%s, серия %d", animeTitle, epNum)
		}
	}
	if kind == "article_comment" && artSlug != "" {
		row.TargetURL = "/articles/" + artSlug
		row.TargetTitle = artTitle
	}
	return row
}

func listSanctionRow(r db.ListViewerSanctionsRow) view.AdminSanctionRow {
	row := view.AdminSanctionRow{
		ID: r.ID, ViewerID: r.ViewerID, Nickname: comment.Author(r.Nickname, pgtype.Int8{Int64: r.ViewerID, Valid: true}),
		Kind: r.Kind, KindLabel: moderation.KindLabel(r.Kind), Reason: r.Reason, Issuer: r.IssuerName,
		Starts: formatTS(r.StartsAt), Active: r.Active.Valid && r.Active.Bool, Permanent: !r.EndsAt.Valid, Revoked: r.RevokedAt.Valid,
	}
	if r.EndsAt.Valid {
		row.Ends = moderation.FormatUntil(r.EndsAt.Time)
	} else {
		row.Ends = "бессрочно"
	}
	if r.RevokedAt.Valid {
		row.Active = false
	}
	return row
}

func getSanctionRow(r db.GetViewerSanctionRow) view.AdminSanctionRow {
	active := !r.RevokedAt.Valid && (!r.EndsAt.Valid || r.EndsAt.Time.After(time.Now()))
	row := view.AdminSanctionRow{
		ID: r.ID, ViewerID: r.ViewerID, Nickname: comment.Author(r.Nickname, pgtype.Int8{Int64: r.ViewerID, Valid: true}),
		Kind: r.Kind, KindLabel: moderation.KindLabel(r.Kind), Reason: r.Reason, Issuer: r.IssuerName,
		Starts: formatTS(r.StartsAt), Active: active, Permanent: !r.EndsAt.Valid, Revoked: r.RevokedAt.Valid,
	}
	if r.EndsAt.Valid {
		row.Ends = moderation.FormatUntil(r.EndsAt.Time)
	} else {
		row.Ends = "бессрочно"
	}
	return row
}

func listAppealRow(r db.ListSanctionAppealsRow) view.AdminAppealRow {
	row := view.AdminAppealRow{
		ID: r.ID, SanctionID: r.SanctionID, ViewerID: r.ViewerID, IssuedBy: r.IssuedBy.Int64,
		Nickname: comment.Author(r.Nickname, pgtype.Int8{Int64: r.ViewerID, Valid: true}),
		Kind:     r.Kind, KindLabel: moderation.KindLabel(r.Kind), Reason: r.SanctionReason, Body: r.Body,
		Status: r.Status, Note: r.Note, At: formatTS(r.CreatedAt), Decided: formatTS(r.DecidedAt), Decider: r.DeciderName,
	}
	if r.EndsAt.Valid {
		row.Ends = moderation.FormatUntil(r.EndsAt.Time)
	} else {
		row.Ends = "бессрочно"
	}
	return row
}

func getAppealRow(r db.GetSanctionAppealRow) view.AdminAppealRow {
	row := view.AdminAppealRow{
		ID: r.ID, SanctionID: r.SanctionID, ViewerID: r.ViewerID, IssuedBy: r.IssuedBy.Int64,
		Nickname: comment.Author(r.Nickname, pgtype.Int8{Int64: r.ViewerID, Valid: true}),
		Kind:     r.Kind, KindLabel: moderation.KindLabel(r.Kind), Reason: r.SanctionReason, Body: r.Body,
		Status: r.Status, Note: r.Note, At: formatTS(r.CreatedAt), Decided: formatTS(r.DecidedAt), Decider: r.DeciderName,
	}
	if r.EndsAt.Valid {
		row.Ends = moderation.FormatUntil(r.EndsAt.Time)
	} else {
		row.Ends = "бессрочно"
	}
	return row
}
