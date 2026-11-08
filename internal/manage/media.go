package manage

import (
	"goanime/internal/geoip"

	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
)

// L2, этап 5 (ADR 0011): исходное видео эпизода и задачи media-worker.

var (
	// ErrHasSource — у эпизода уже есть исходник (замена — только явно, --replace).
	ErrHasSource = errors.New("manage: у эпизода уже есть исходное видео")
	// ErrNoMedia — хранилище исходников не настроено (APP_MEDIA_DIR).
	ErrNoMedia = errors.New("manage: хранилище исходников не настроено")
)

// ImportResult — что записано.
type ImportResult struct {
	SourceID, JobID int64
	Key             string
	Size            int64
	Container       string
	Replaced        bool
}

// ImportSource (bin/admin media-import): копирует файл в хранилище, затем одной транзакцией —
// исходник, задача probe и запись журнала. replace=false при существующем исходнике — ErrHasSource.
// Прежний файл удаляется после фиксации, новый — при откате.
func (s Service) ImportSource(ctx context.Context, a Actor, episodeID int64, path string, replace bool, maxBytes int64) (ImportResult, error) {
	if s.Media == nil {
		return ImportResult{}, ErrNoMedia
	}
	q0 := db.New(s.DB)
	if _, err := q0.MediaEpisodeExists(ctx, episodeID); err != nil {
		return ImportResult{}, mapErr(err)
	}
	if _, err := q0.MediaSourceByEpisode(ctx, episodeID); err == nil && !replace {
		return ImportResult{}, ErrHasSource
	}
	im, err := s.Media.Import(path, maxBytes)
	if err != nil {
		return ImportResult{}, err
	}
	res := ImportResult{Key: im.Key, Size: im.Size, Container: im.Container}
	var oldKey string
	err = s.tx(ctx, func(q *db.Queries) error {
		ep, err := q.MediaEpisodeExists(ctx, episodeID)
		if err != nil {
			return err
		}
		old, err := q.MediaSourceByEpisode(ctx, episodeID)
		switch {
		case err == nil && !replace:
			return ErrHasSource
		case err == nil:
			if err := q.MediaDeleteSource(ctx, old.ID); err != nil {
				return err
			}
			oldKey, res.Replaced = old.StorageKey, true
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
		if res.SourceID, err = q.MediaInsertSource(ctx, db.MediaInsertSourceParams{
			EpisodeID: episodeID, StorageKey: im.Key, SizeBytes: im.Size, Container: im.Container}); err != nil {
			return err
		}
		if res.JobID, err = q.MediaInsertJob(ctx, db.MediaInsertJobParams{Kind: "probe", SourceID: res.SourceID}); err != nil {
			return err
		}
		return audit(ctx, q, a, "media.import", "episode", episodeID, map[string]any{
			"anime": ep.Slug, "number": ep.Number, "key": im.Key, "key_old": oldKey, "bytes": im.Size,
			"container": im.Container, "job": res.JobID})
	})
	if err != nil {
		if rmErr := s.Media.Remove(im.Key); rmErr != nil {
			logRemoveErr(im.Key, rmErr)
		}
		return ImportResult{}, err
	}
	if oldKey != "" {
		if err := s.Media.Remove(oldKey); err != nil {
			logRemoveErr(oldKey, err)
		}
	}
	return res, nil
}

// EpisodeSource — исходник эпизода и последняя задача; ErrNotFound — исходника нет.
func (s Service) EpisodeSource(ctx context.Context, episodeID int64) (db.AdminEpisodeSourceRow, error) {
	r, err := db.New(s.DB).AdminEpisodeSource(ctx, episodeID)
	return r, mapErr(err)
}

// PlayableHLS — ключ HLS опубликованного эпизода (ADR 0013), если права действуют в стране зрителя
// (country — ISO-код из локальной GeoIP-базы или "" — неизвестна, тогда только права WW; ADR 0022).
// ErrNotFound — нельзя смотреть.
func (s Service) PlayableHLS(ctx context.Context, episodeID int64, country string) (string, error) {
	k, err := db.New(s.DB).PlayableHLS(ctx, db.PlayableHLSParams{EpisodeID: episodeID, Country: geoip.Code(country)})
	return k, mapErr(err)
}

// MediaJobs — последние задачи (до 100); onlyFailed — раздел «Ошибки обработки».
func (s Service) MediaJobs(ctx context.Context, onlyFailed bool) ([]db.AdminListMediaJobsRow, error) {
	return db.New(s.DB).AdminListMediaJobs(ctx, onlyFailed)
}

// RetryJob — «Повторить» (failed/cancelled → queued, попытки заново). ErrNoChange — состояние не то,
// ErrConflict — по исходнику уже есть активная задача того же вида.
func (s Service) RetryJob(ctx context.Context, a Actor, id int64) (int64, error) {
	return s.jobAction(ctx, a, id, "media.job_retry", func(q *db.Queries) (int64, error) { return q.AdminRetryMediaJob(ctx, id) })
}

// CancelJob — «Отменить» (queued/processing → cancelled); идущая обработка прерывается при продлении аренды.
func (s Service) CancelJob(ctx context.Context, a Actor, id int64) (int64, error) {
	return s.jobAction(ctx, a, id, "media.job_cancel", func(q *db.Queries) (int64, error) { return q.AdminCancelMediaJob(ctx, id) })
}

// jobAction возвращает id эпизода задачи (куда вернуться после действия).
func (s Service) jobAction(ctx context.Context, a Actor, id int64, action string, f func(q *db.Queries) (int64, error)) (int64, error) {
	var episode int64
	err := s.tx(ctx, func(q *db.Queries) error {
		j, err := q.AdminGetMediaJob(ctx, id)
		if err != nil {
			return err
		}
		episode = j.EpisodeID
		n, err := f(q)
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		return audit(ctx, q, a, action, "media_job", id, map[string]any{"kind": j.Kind, "state_old": string(j.State), "episode": j.EpisodeID})
	})
	return episode, err
}
