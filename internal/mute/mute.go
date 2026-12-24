// Package mute — пользовательский mute: зритель скрывает для себя комментарии другого зрителя (ADR 0094, флаг user_mute).
// Скрытие действует только для того, кто его включил: скрытый зритель не уведомляется, модерация и другие зрители
// видят комментарии как раньше.
package mute

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
)

var (
	// ErrNotFound — комментарий, профиль или зритель не найден (или недоступен).
	ErrNotFound = errors.New("mute: не найдено")
	// ErrSelf — попытка скрыть самого себя.
	ErrSelf = errors.New("mute: нельзя скрыть себя")
	// ErrLimit — достигнут предел числа скрытых пользователей.
	ErrLimit = errors.New("mute: достигнут предел")
)

// MaxMutes — предел числа скрытых пользователей на одного зрителя.
const MaxMutes = 500

// Service — операции mute.
type Service struct {
	DB *pgxpool.Pool
}

func (s Service) q() *db.Queries { return db.New(s.DB) }

// Mute скрывает target для viewer. Повторное скрытие ничего не меняет.
func (s Service) Mute(ctx context.Context, viewer, target int64) error {
	if viewer <= 0 || target <= 0 {
		return ErrNotFound
	}
	if viewer == target {
		return ErrSelf
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // после Commit — no-op; иначе снимает блокировку строки при ошибке
	q := db.New(tx)
	if _, err := q.LockViewerForMute(ctx, viewer); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	ok, err := q.MuteTargetExists(ctx, target)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	exists, err := q.ViewerMuteExists(ctx, db.ViewerMuteExistsParams{UserID: viewer, MutedUserID: target})
	if err != nil {
		return err
	}
	if !exists {
		n, err := q.CountViewerMutes(ctx, viewer)
		if err != nil {
			return err
		}
		if n >= MaxMutes {
			return ErrLimit
		}
		if err := q.InsertViewerMute(ctx, db.InsertViewerMuteParams{UserID: viewer, MutedUserID: target}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// Unmute снимает скрытие. Если скрытия не было, ничего не меняет.
func (s Service) Unmute(ctx context.Context, viewer, target int64) error {
	if viewer <= 0 || target <= 0 {
		return nil
	}
	_, err := s.q().DeleteViewerMute(ctx, db.DeleteViewerMuteParams{UserID: viewer, MutedUserID: target})
	return err
}

func author(id int64, err error) (int64, error) {
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && id == 0) {
		return 0, ErrNotFound
	}
	return id, err
}

// EpisodeCommentAuthor — автор видимого комментария серии; удалённый аккаунт — ErrNotFound.
func (s Service) EpisodeCommentAuthor(ctx context.Context, slug string, number int, commentID int64) (int64, error) {
	id, err := s.q().EpisodeCommentMuteAuthor(ctx, db.EpisodeCommentMuteAuthorParams{CommentID: commentID, Slug: slug, Number: int32(number)})
	return author(id, err)
}

// ArticleCommentAuthor — автор видимого комментария статьи; удалённый аккаунт — ErrNotFound.
func (s Service) ArticleCommentAuthor(ctx context.Context, slug string, commentID int64) (int64, error) {
	id, err := s.q().ArticleCommentMuteAuthor(ctx, db.ArticleCommentMuteAuthorParams{CommentID: commentID, Slug: slug})
	return author(id, err)
}

// ProfileTarget — зритель открытого публичного профиля по коду.
func (s Service) ProfileTarget(ctx context.Context, code string) (int64, error) {
	id, err := s.q().PublicProfileMuteTarget(ctx, code)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// MutedSet — множество зрителей, которых скрыл viewer.
func (s Service) MutedSet(ctx context.Context, viewer int64) (map[int64]bool, error) {
	if viewer <= 0 {
		return nil, nil
	}
	ids, err := s.q().ListMutedIDs(ctx, viewer)
	if err != nil {
		return nil, err
	}
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set, nil
}

// Entry — строка списка «Скрытые пользователи» (только публичные поля).
type Entry struct {
	UserID    int64
	Nickname  string
	PublicID  string // код открытого профиля или ""
	AvatarKey string
	CreatedAt time.Time
}

// List — страница списка скрытых (новые сверху) и признак следующей страницы.
func (s Service) List(ctx context.Context, viewer int64, page, perPage int) ([]Entry, bool, error) {
	if page < 1 {
		page = 1
	}
	rows, err := s.q().ListViewerMutes(ctx, db.ListViewerMutesParams{UserID: viewer, Lim: int32(perPage + 1), Off: int32((page - 1) * perPage)})
	if err != nil {
		return nil, false, fmt.Errorf("mute: list: %w", err)
	}
	more := len(rows) > perPage
	if more {
		rows = rows[:perPage]
	}
	out := make([]Entry, 0, len(rows))
	for _, r := range rows {
		out = append(out, Entry{UserID: r.MutedUserID, Nickname: r.Nickname, PublicID: r.PublicID, AvatarKey: r.AvatarKey, CreatedAt: r.CreatedAt.Time})
	}
	return out, more, nil
}

// Count — сколько пользователей скрыл viewer.
func (s Service) Count(ctx context.Context, viewer int64) (int64, error) {
	return s.q().CountViewerMutes(ctx, viewer)
}
