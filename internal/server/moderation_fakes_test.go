package server

import (
	"context"
	"time"

	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/moderation"
	"goanime/web/view"
)

type fakeModerator struct {
	issued  int
	revoked int
	decided int

	listFilter            string
	listBefore, listAfter int64
	sanctionsViewer       int64
	sanctionsActive       bool
	reports               []db.ListCommentReportsRow
	sanctions             []db.ListViewerSanctionsRow
	appeals               []db.ListSanctionAppealsRow
	episodeComments       []db.AdminListEpisodeCommentsRow
}

func (f *fakeModerator) Active(context.Context, int64) ([]view.SanctionNotice, error) {
	return nil, nil
}
func (f *fakeModerator) Has(context.Context, int64, string) (bool, error) { return false, nil }
func (f *fakeModerator) LoginBlock(context.Context, int64) (string, time.Time, bool, error) {
	return "", time.Time{}, false, nil
}
func (f *fakeModerator) Issue(_ context.Context, _ manage.Actor, viewerID int64, _, _ string, _ *time.Time) (int64, error) {
	if viewerID <= 0 {
		return 0, moderation.ErrNotFound
	}
	f.issued++
	return 1, nil
}
func (f *fakeModerator) Revoke(_ context.Context, _ manage.Actor, _ int64, _ string) error {
	f.revoked++
	return nil
}
func (f *fakeModerator) ListSanctions(_ context.Context, viewerID int64, onlyActive bool, before, after int64) ([]db.ListViewerSanctionsRow, error) {
	f.sanctionsViewer, f.sanctionsActive, f.listBefore, f.listAfter = viewerID, onlyActive, before, after
	return f.sanctions, nil
}
func (f *fakeModerator) Sanction(_ context.Context, id int64) (db.GetViewerSanctionRow, error) {
	if id != 1 {
		return db.GetViewerSanctionRow{}, moderation.ErrNotFound
	}
	return db.GetViewerSanctionRow{ID: 1, ViewerID: 2, Nickname: "viewer", Kind: moderation.KindComments, Reason: "спам"}, nil
}
func (f *fakeModerator) ViewerCard(_ context.Context, id int64) (db.GetViewerModerationCardRow, error) {
	if id != 1 && id != 2 {
		return db.GetViewerModerationCardRow{}, moderation.ErrNotFound
	}
	return db.GetViewerModerationCardRow{ID: id, Nickname: "viewer"}, nil
}
func (f *fakeModerator) Appeal(context.Context, int64, int64, string) (int64, error) { return 1, nil }
func (f *fakeModerator) ListAppeals(_ context.Context, status string, before, after int64) ([]db.ListSanctionAppealsRow, error) {
	f.listFilter, f.listBefore, f.listAfter = status, before, after
	return f.appeals, nil
}
func (f *fakeModerator) AppealByID(_ context.Context, id int64) (db.GetSanctionAppealRow, error) {
	if id != 1 {
		return db.GetSanctionAppealRow{}, moderation.ErrNotFound
	}
	return db.GetSanctionAppealRow{ID: 1, SanctionID: 1, ViewerID: 2, Nickname: "viewer", Body: "прошу снять", Status: "open", Kind: moderation.KindComments, SanctionReason: "спам"}, nil
}
func (f *fakeModerator) DecideAppeal(_ context.Context, _ manage.Actor, _ string, _ int64, _ bool, _ string) error {
	f.decided++
	return nil
}
func (f *fakeModerator) ListReports(_ context.Context, status string, before, after int64) ([]db.ListCommentReportsRow, error) {
	f.listFilter, f.listBefore, f.listAfter = status, before, after
	return f.reports, nil
}
func (f *fakeModerator) Report(_ context.Context, id int64) (db.GetCommentReportRow, error) {
	if id != 1 {
		return db.GetCommentReportRow{}, moderation.ErrNotFound
	}
	return db.GetCommentReportRow{ID: 1, TargetKind: "episode_comment", TargetID: 1, Reason: "spam", Status: "open", Body: "текст", AuthorName: "автор", ReporterName: "репортер"}, nil
}
func (f *fakeModerator) HandleReport(_ context.Context, _ manage.Actor, _ int64, _ bool, _ string) error {
	return nil
}
func (f *fakeModerator) HideEpisodeComment(context.Context, manage.Actor, int64) error   { return nil }
func (f *fakeModerator) UnhideEpisodeComment(context.Context, manage.Actor, int64) error { return nil }
func (f *fakeModerator) DeleteEpisodeComment(context.Context, manage.Actor, int64) error { return nil }
func (f *fakeModerator) ListEpisodeComments(_ context.Context, filter string, before, after int64) ([]db.AdminListEpisodeCommentsRow, error) {
	f.listFilter, f.listBefore, f.listAfter = filter, before, after
	return f.episodeComments, nil
}

type fakeEpisodeComments struct{}

func (f *fakeEpisodeComments) Thread(context.Context, string, int64, int64, string) (view.CommentThread, error) {
	return view.CommentThread{Allowed: true, AnimeSlug: "lantern", Number: 1}, nil
}
func (f *fakeEpisodeComments) Add(context.Context, string, int64, int64, string, string, int64) (int64, error) {
	return 1, nil
}
func (f *fakeEpisodeComments) Edit(context.Context, string, int64, int64, int64, string, string) error {
	return nil
}
func (f *fakeEpisodeComments) DeleteOwn(context.Context, string, int64, int64, int64, string) error {
	return nil
}
func (f *fakeEpisodeComments) Report(context.Context, string, int64, int64, int64, string, string, string) error {
	return nil
}
