package manage

import (
	"context"
	"errors"
	"strings"

	"goanime/internal/db"
	"goanime/internal/frame"
)

// FrameItem — кадр в админке и (после проверки прав) на публичной странице.
type FrameItem struct {
	ID       int64
	Position int
	Key      string
	Alt      string
	URL      string
	ThumbURL string
}

func frameURLs(key string) (full, thumb string) {
	return "/media/frames/" + key + frame.Ext, "/media/frames/" + key + frame.ThumbSuf + frame.Ext
}

func asFrameItem(r db.AnimeFrame) FrameItem {
	full, thumb := frameURLs(r.Key)
	return FrameItem{ID: r.ID, Position: int(r.Position), Key: r.Key, Alt: r.Alt, URL: full, ThumbURL: thumb}
}

// FramesEnabled — каталог загрузок задан.
func (s Service) FramesEnabled() bool { return s.Frames != nil }

// ListFrames — кадры тайтла по порядку (админка, без проверки публичных прав).
func (s Service) ListFrames(ctx context.Context, animeID int64) ([]FrameItem, error) {
	rows, err := db.New(s.DB).ListAnimeFrames(ctx, animeID)
	if err != nil {
		return nil, mapErr(err)
	}
	out := make([]FrameItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, asFrameItem(r))
	}
	return out, nil
}

// PublicFrames — кадры для страницы тайтла: только при действующем promo и не для demo-*.
func (s Service) PublicFrames(ctx context.Context, animeID int64, slug string) ([]FrameItem, error) {
	if strings.HasPrefix(slug, "demo-") {
		return nil, nil
	}
	ok, err := db.New(s.DB).AnimeFramesPublicOK(ctx, animeID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	return s.ListFrames(ctx, animeID)
}

// AddFrame сохраняет уже перекодированные байты, ставит кадр в конец (1..8).
func (s Service) AddFrame(ctx context.Context, a Actor, animeID int64, full, thumb []byte, alt string) (FrameItem, error) {
	var item FrameItem
	if s.Frames == nil {
		return item, errors.New("manage: загрузка кадров выключена")
	}
	var key string
	err := s.tx(ctx, func(q *db.Queries) error {
		an, err := q.AdminGetAnime(ctx, animeID)
		if err != nil {
			return err
		}
		if strings.HasPrefix(an.Slug, "demo-") {
			return frame.ErrDemo
		}
		n, err := q.CountAnimeFrames(ctx, animeID)
		if err != nil {
			return err
		}
		if int(n) >= frame.MaxFrames {
			return frame.ErrFull
		}
		pos, err := q.NextFramePosition(ctx, animeID)
		if err != nil {
			return err
		}
		key, err = s.Frames.Save(full, thumb)
		if err != nil {
			return err
		}
		row, err := q.InsertAnimeFrame(ctx, db.InsertAnimeFrameParams{AnimeID: animeID, Position: pos + 1, Key: key, Alt: alt})
		if err != nil {
			_ = s.Frames.Remove(key)
			return err
		}
		item = asFrameItem(row)
		return audit(ctx, q, a, "anime.frame_add", "anime", animeID, map[string]any{"frame_id": row.ID, "position": row.Position})
	})
	return item, mapErr(err)
}

// DeleteFrame удаляет запись и файлы.
func (s Service) DeleteFrame(ctx context.Context, a Actor, animeID, frameID int64) error {
	var key string
	var pos int16
	err := s.tx(ctx, func(q *db.Queries) error {
		row, err := q.GetAnimeFrame(ctx, db.GetAnimeFrameParams{ID: frameID, AnimeID: animeID})
		if err != nil {
			return err
		}
		key, pos = row.Key, row.Position
		if _, err := q.DeleteAnimeFrame(ctx, db.DeleteAnimeFrameParams{ID: frameID, AnimeID: animeID}); err != nil {
			return err
		}
		// сдвигаем хвост, чтобы позиции оставались плотными 1..n
		rest, err := q.ListAnimeFrames(ctx, animeID)
		if err != nil {
			return err
		}
		for _, r := range rest {
			if r.Position > pos {
				if err := q.UpdateFramePosition(ctx, db.UpdateFramePositionParams{ID: r.ID, Position: r.Position - 1, AnimeID: animeID}); err != nil {
					return err
				}
			}
		}
		return audit(ctx, q, a, "anime.frame_delete", "anime", animeID, map[string]any{"frame_id": frameID, "position": pos})
	})
	if err != nil {
		return mapErr(err)
	}
	return s.Frames.Remove(key)
}

// MoveFrame меняет кадр местами с соседом ("up" — ближе к началу, "down" — к концу).
func (s Service) MoveFrame(ctx context.Context, a Actor, animeID, frameID int64, dir string) error {
	if dir != "up" && dir != "down" {
		return Invalid{"dir": "неверное направление"}
	}
	return mapErr(s.tx(ctx, func(q *db.Queries) error {
		row, err := q.GetAnimeFrame(ctx, db.GetAnimeFrameParams{ID: frameID, AnimeID: animeID})
		if err != nil {
			return err
		}
		all, err := q.ListAnimeFrames(ctx, animeID)
		if err != nil {
			return err
		}
		var neighbor *db.AnimeFrame
		for i, r := range all {
			if r.ID != row.ID {
				continue
			}
			if dir == "up" && i > 0 {
				neighbor = &all[i-1]
			}
			if dir == "down" && i+1 < len(all) {
				neighbor = &all[i+1]
			}
			break
		}
		if neighbor == nil {
			return ErrNoChange
		}
		apos, bpos := row.Position, neighbor.Position
		// UNIQUE (anime_id, position) DEFERRABLE INITIALLY DEFERRED — проверка в конце транзакции.
		if err := q.UpdateFramePosition(ctx, db.UpdateFramePositionParams{ID: row.ID, Position: bpos, AnimeID: animeID}); err != nil {
			return err
		}
		if err := q.UpdateFramePosition(ctx, db.UpdateFramePositionParams{ID: neighbor.ID, Position: apos, AnimeID: animeID}); err != nil {
			return err
		}
		return audit(ctx, q, a, "anime.frame_reorder", "anime", animeID, map[string]any{"frame_id": frameID, "dir": dir})
	}))
}

func (s Service) removeFrames(keys []string) {
	if s.Frames == nil {
		return
	}
	for _, k := range keys {
		if err := s.Frames.Remove(k); err != nil {
			// не валим удаление тайтла из-за файла; ключ уже не в БД
			_ = err
		}
	}
}

// FramesPublicOK — действующая запись прав тайтла со способом promo (для выдачи /media/frames).
func (s Service) FramesPublicOK(ctx context.Context, animeID int64) (bool, error) {
	return db.New(s.DB).AnimeFramesPublicOK(ctx, animeID)
}

// AnimeByFrameKey — тайтл, которому принадлежит ключ файла.
func (s Service) AnimeByFrameKey(ctx context.Context, key string) (db.AnimeIDByFrameKeyRow, error) {
	r, err := db.New(s.DB).AnimeIDByFrameKey(ctx, key)
	return r, mapErr(err)
}
