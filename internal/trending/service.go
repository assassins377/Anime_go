package trending

import (
	"context"

	"goanime/internal/db"
)

// Service пишет и читает уникальные просмотры через sqlc.
type Service struct {
	Q *db.Queries
}

// Record вставляет суточный зачёт, если серия сейчас воспроизводима в стране зрителя.
func (s Service) Record(ctx context.Context, episodeID int64, country string, viewerHash []byte) (playable, recorded bool, err error) {
	if s.Q == nil || len(viewerHash) != KeySize || episodeID <= 0 {
		return false, false, nil
	}
	row, err := s.Q.InsertUniqueView(ctx, db.InsertUniqueViewParams{
		EpisodeID:  episodeID,
		Country:    country,
		ViewerHash: viewerHash,
	})
	if err != nil {
		return false, false, err
	}
	return row.Playable, row.Recorded, nil
}

// Purge удаляет сырые события и агрегаты старше EventRetainDays (события) и DailyRetainDays (агрегаты). Возвращает числа удалённых строк.
func (s Service) Purge(ctx context.Context) (events, daily int64, err error) {
	if s.Q == nil {
		return 0, 0, nil
	}
	if events, err = s.Q.DeleteOldViewEvents(ctx, EventRetainDays); err != nil {
		return events, 0, err
	}
	daily, err = s.Q.DeleteOldViewDaily(ctx, DailyRetainDays)
	return events, daily, err
}
