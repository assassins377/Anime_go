package server

import (
	"context"

	"goanime/internal/mute"
)

// fakeMutes — пустая реализация UserMutes для сверки маршрутов (routes_test.go).
type fakeMutes struct{}

func (fakeMutes) Mute(context.Context, int64, int64) error   { return nil }
func (fakeMutes) Unmute(context.Context, int64, int64) error { return nil }
func (fakeMutes) EpisodeCommentAuthor(context.Context, string, int, int64) (int64, error) {
	return 0, mute.ErrNotFound
}
func (fakeMutes) ArticleCommentAuthor(context.Context, string, int64) (int64, error) {
	return 0, mute.ErrNotFound
}
func (fakeMutes) ProfileTarget(context.Context, string) (int64, error) { return 0, mute.ErrNotFound }
func (fakeMutes) MutedSet(context.Context, int64) (map[int64]bool, error) {
	return nil, nil
}
func (fakeMutes) List(context.Context, int64, int, int) ([]mute.Entry, bool, error) {
	return nil, false, nil
}
func (fakeMutes) Count(context.Context, int64) (int64, error) { return 0, nil }

var _ UserMutes = fakeMutes{}
