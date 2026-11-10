package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/probe"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminMedia — исходное видео и задачи media-worker (реализует manage.Service; ADR 0011).
// nil в Deps — пункта «Видео», блока на странице эпизода и маршрутов /admin/media нет.
type AdminMedia interface {
	EpisodeSource(ctx context.Context, episodeID int64) (db.AdminEpisodeSourceRow, error)
	MediaJobs(ctx context.Context, onlyFailed bool) ([]db.AdminListMediaJobsRow, error)
	RetryJob(ctx context.Context, a manage.Actor, id int64) (int64, error)
	CancelJob(ctx context.Context, a manage.Actor, id int64) (int64, error)
}

var (
	jobStateLabels = map[string]string{"queued": "В очереди", "processing": "Обрабатывается", "succeeded": "Готово",
		"failed": "Ошибка", "cancelled": "Отменено"}
	jobKindLabels = map[string]string{"probe": "Проверка исходника", "hls": "Нарезка HLS"}
	containerName = map[string]string{"mp4": "MP4/MOV", "matroska": "MKV/WebM"}
)

// sep — разделитель параметров для адреса возврата (в нём уже может быть «?state=failed»).
func sep(path string) string {
	if strings.Contains(path, "?") {
		return "&"
	}
	return "?"
}

// failedURL — раздел «Ошибки обработки» (фильтр страницы /admin/media).
const failedURL = "/admin/media?state=failed"

func canRetry(state string) bool  { return state == "failed" || state == "cancelled" }
func canCancel(state string) bool { return state == "queued" || state == "processing" }

// humanBytes — размер для людей (ГиБ/МиБ).
func humanBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.2f ГиБ", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МиБ", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d байт", n)
}

// probeSummary — строка из сводки ffprobe (только известные поля, текст экранирует templ).
func probeSummary(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	var s probe.Summary
	if err := json.Unmarshal(b, &s); err != nil || s.Width == 0 {
		return ""
	}
	parts := []string{fmt.Sprintf("%d×%d", s.Width, s.Height), s.VideoCodec}
	if s.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%g к/с", s.FPS))
	}
	d := int(s.DurationS)
	parts = append(parts, fmt.Sprintf("%d:%02d:%02d", d/3600, d/60%60, d%60))
	a := fmt.Sprintf("аудио: %d", s.AudioTracks)
	if len(s.AudioCodecs) > 0 {
		a += " (" + strings.Join(s.AudioCodecs, ", ") + ")"
	}
	return strings.Join(append(parts, a), " · ")
}

// hlsSummary — «480p, 720p · 12.3 МиБ»; пусто — HLS ещё нет.
func hlsSummary(profiles string, bytes int64) string {
	if profiles == "" {
		return ""
	}
	return strings.ReplaceAll(profiles, ",", ", ") + " · " + humanBytes(bytes)
}

func hlsTime(t pgtype.Timestamptz) string {
	if !t.Valid {
		return ""
	}
	return fmtTime(t.Time)
}

// importCommand — команда загрузки на сервере (id эпизода — число из БД).
func importCommand(episodeID int64, replace bool) string {
	c := fmt.Sprintf("bin/admin media-import %d /путь/к/файлу", episodeID)
	if replace {
		c += " --replace"
	}
	return c
}

// loadSource — блок «Исходное видео» для страницы эпизода; ошибка БД не ломает страницу.
func loadSource(ctx context.Context, am AdminMedia, episodeID int64) view.AdminSource {
	r, err := am.EpisodeSource(ctx, episodeID)
	if errors.Is(err, manage.ErrNotFound) {
		return view.AdminSource{Command: importCommand(episodeID, false)}
	}
	if err != nil {
		slog.Error("admin media: исходник эпизода", "episode", episodeID, "err", err)
		return view.AdminSource{Command: importCommand(episodeID, false), Error: "Не удалось загрузить сведения об исходнике."}
	}
	src := view.AdminSource{Present: true, Size: humanBytes(r.SizeBytes), Container: containerName[r.Container], Uploaded: fmtTime(r.CreatedAt.Time),
		HLS: hlsSummary(r.HlsProfiles.String, r.HlsBytes.Int64), HLSAt: hlsTime(r.HlsAt),
		JobKind: jobKindLabels[r.JobKind], JobID: r.JobID, State: r.JobState, StateLabel: jobStateLabels[r.JobState], Error: r.JobError.String, Summary: probeSummary(r.Probe),
		CanRetry: r.JobID != 0 && canRetry(r.JobState), CanCancel: r.JobID != 0 && canCancel(r.JobState), Command: importCommand(episodeID, true)}
	if r.JobMaxAttempts > 0 && r.JobState != "succeeded" {
		src.Attempts = fmt.Sprintf("%d из %d", r.JobAttempts, r.JobMaxAttempts)
	}
	if src.StateLabel == "" {
		src.StateLabel = "Нет задачи"
	}
	return src
}

func registerAdminMedia(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	notFound func(error) error,
	redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar,
	page func(string) view.Page,
) {
	am := k.d.AdminMedia
	if am == nil {
		return
	}
	e.GET("/admin/media", h(func(c *echo.Context, s auth.Session) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		failed := c.QueryParam("state") == "failed"
		rows, err := am.MediaJobs(ctx, failed)
		if err != nil {
			return err
		}
		m := view.AdminMedia{Bar: bar(c, s, "media"), Failed: failed, Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")]}
		for _, r := range rows {
			st := string(r.State)
			it := view.AdminMediaJob{ID: r.ID, KindLabel: jobKindLabels[r.Kind], State: st, StateLabel: jobStateLabels[st],
				Attempts: fmt.Sprintf("%d из %d", r.Attempts, r.MaxAttempts), Error: r.LastError.String, Updated: fmtTime(r.UpdatedAt.Time),
				Episode: fmt.Sprintf("%s — эпизод %d", r.AnimeTitle, r.EpisodeNumber), EpisodeURL: fmt.Sprintf("/admin/episodes/%d", r.EpisodeID),
				CanRetry: canRetry(st), CanCancel: canCancel(st), From: map[bool]string{true: "failed", false: "list"}[failed]}
			m.Items = append(m.Items, it)
		}
		title := "Видео"
		if failed {
			title = "Ошибки обработки"
		}
		return render(c, http.StatusOK, templates.AdminMedia(page(title), m))
	}), k.mw...)
	action := func(do func(ctx context.Context, a manage.Actor, id int64) (int64, error), ok string) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			jid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			ep, err := do(ctx, k.actor(c, s), jid)
			back := "/admin/media"
			switch from := c.FormValue("from"); {
			case from == "episode" && ep > 0:
				back = fmt.Sprintf("/admin/episodes/%d", ep)
			case from == "failed":
				back = failedURL
			}
			switch {
			case errors.Is(err, manage.ErrNoChange):
				return redirect(c, back, "e", "job_state")
			case errors.Is(err, manage.ErrConflict):
				return redirect(c, back, "e", "job_active")
			case err != nil:
				return notFound(err)
			}
			return redirect(c, back, "ok", ok)
		})
	}
	e.POST("/admin/media/jobs/:id/retry", action(am.RetryJob, "job_retry"), k.mw...)
	e.POST("/admin/media/jobs/:id/cancel", action(am.CancelJob, "job_cancel"), k.mw...)
}
