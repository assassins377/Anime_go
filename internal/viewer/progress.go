package viewer

// Продолжение просмотра и история (L3, этап 2; ADR 0017). Владелец — только из токена сессии:
// номер серии из запроса используется вместе с user_id сессии, чужой прогресс прочитать или
// переписать нельзя. Сохраняется только прогресс серии, которую сейчас можно смотреть.

import (
	"goanime/internal/geoip"
	"goanime/internal/i18n"

	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/db"
)

// MaxMediaSec — верхняя граница позиции и длительности (сутки), как CHECK в миграции 00018.
const MaxMediaSec = 86400

// HistoryLimit — сколько последних просмотров показывать.
const HistoryLimit = 50

// ContinueLimit — сколько незавершённых серий на главной (ADR 0030).
const ContinueLimit = 8

// ErrProgress — позиция или длительность вне допустимого диапазона.
var ErrProgress = errors.New("viewer: неверный прогресс")

// ContinueItem — незавершённая серия для блока на главной.
type ContinueItem struct {
	EpisodeID  int64
	AnimeID    int64
	AnimeSlug  string
	AnimeTitle string
	Number     int
	Position   int
	Duration   int
	Updated    time.Time
}

// HistoryItem — строка истории просмотра.
type HistoryItem struct {
	EpisodeID  int64
	AnimeSlug  string
	AnimeTitle string
	Number     int
	Position   int
	Duration   int
	Updated    time.Time
}

// SaveProgress — запомнить позицию серии. ErrNotFound — серию сейчас нельзя смотреть
// (не опубликована, нет HLS или прав), ErrProgress — значения вне диапазона.
// country — страна зрителя из локальной GeoIP-базы или "" (ADR 0022), как у PlayableHLS.
func (s Service) SaveProgress(ctx context.Context, tok string, episodeID int64, pos, dur int, country string) error {
	if episodeID <= 0 || pos < 0 || dur < 0 || pos > MaxMediaSec || dur > MaxMediaSec {
		return ErrProgress
	}
	if dur > 0 && pos > dur {
		pos = dur
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	if !se.RememberProgress {
		return nil
	}
	n, err := db.New(s.DB).UpsertWatchProgress(ctx, db.UpsertWatchProgressParams{UserID: se.UserID, EpisodeID: episodeID, PositionSec: int32(pos), DurationSec: int32(dur), Country: geoip.Code(country)})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Progress — сохранённая позиция серии; нет записи — 0, 0, nil.
func (s Service) Progress(ctx context.Context, tok string, episodeID int64) (pos, dur int, err error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return 0, 0, err
	}
	r, err := db.New(s.DB).GetWatchProgress(ctx, db.GetWatchProgressParams{UserID: se.UserID, EpisodeID: episodeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	return int(r.PositionSec), int(r.DurationSec), nil
}

// History — последние просмотры (до HistoryLimit), новые первыми; снятые с публикации не показываются.
func (s Service) History(ctx context.Context, tok string) ([]HistoryItem, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(s.DB).ListWatchHistory(ctx, db.ListWatchHistoryParams{UserID: se.UserID, Lim: HistoryLimit})
	if err != nil {
		return nil, err
	}
	out := make([]HistoryItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, HistoryItem{EpisodeID: r.EpisodeID, AnimeSlug: r.AnimeSlug, AnimeTitle: i18n.Pick(ctx, r.AnimeTitle, r.AnimeTitleEn), Number: int(r.EpisodeNumber),
			Position: int(r.PositionSec), Duration: int(r.DurationSec), Updated: r.UpdatedAt.Time})
	}
	return out, nil
}

// ClearHistory — удалить весь свой прогресс и историю.
func (s Service) ClearHistory(ctx context.Context, tok string) (int64, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return 0, err
	}
	return db.New(s.DB).ClearWatchHistory(ctx, se.UserID)
}

// HideProgress — скрыть карточку на главной, не удаляя прогресс и историю (ADR 0030).
// Чужую строку затронуть нельзя: в условии всегда user_id сессии. Нет строки — тихий успех.
func (s Service) HideProgress(ctx context.Context, tok string, episodeID int64) error {
	if episodeID <= 0 {
		return nil
	}
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	_, err = db.New(s.DB).HideContinueWatching(ctx, db.HideContinueWatchingParams{UserID: se.UserID, EpisodeID: episodeID})
	return err
}

// ContinueWatching — последние незавершённые серии, которые зрителю сейчас можно смотреть.
func (s Service) ContinueWatching(ctx context.Context, tok, country string) ([]ContinueItem, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	rows, err := db.New(s.DB).ListContinueWatching(ctx, db.ListContinueWatchingParams{UserID: se.UserID, Country: geoip.Code(country), Lim: ContinueLimit})
	if err != nil {
		return nil, err
	}
	out := make([]ContinueItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, ContinueItem{EpisodeID: r.EpisodeID, AnimeID: r.AnimeID, AnimeSlug: r.AnimeSlug, AnimeTitle: i18n.Pick(ctx, r.AnimeTitle, r.AnimeTitleEn),
			Number: int(r.EpisodeNumber), Position: int(r.PositionSec), Duration: int(r.DurationSec), Updated: r.UpdatedAt.Time})
	}
	return out, nil
}

// SetWatchPrefs — включить или выключить сохранение прогресса и показ блока на главной.
func (s Service) SetWatchPrefs(ctx context.Context, tok string, remember, show bool) error {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return err
	}
	n, err := db.New(s.DB).UpdateViewerWatchPrefs(ctx, db.UpdateViewerWatchPrefsParams{ID: se.UserID, RememberProgress: remember, ShowContinueWatching: show})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNoSession
	}
	return nil
}

// ResumeAt — с какой секунды продолжить: только если просмотрено хотя бы 10 с и до конца
// осталось больше 30 с (досмотренная серия начинается сначала).
func ResumeAt(pos, dur int) int {
	if pos < 10 || (dur > 0 && pos > dur-30) {
		return 0
	}
	return pos
}

// Percent — доля просмотренного, 0–100 (длительность неизвестна — 0).
func Percent(pos, dur int) int {
	if dur <= 0 {
		return 0
	}
	p := pos * 100 / dur
	return min(max(p, 0), 100)
}
