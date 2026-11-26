package server

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"regexp"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/db"
	"goanime/internal/frame"
	"goanime/internal/manage"
	"goanime/web/view"
)

// PublicFrames — чтение кадров для страницы тайтла и проверки прав выдачи файла.
type PublicFrames interface {
	PublicFrames(ctx context.Context, animeID int64, slug string) ([]manage.FrameItem, error)
	AnimeByFrameKey(ctx context.Context, key string) (db.AnimeIDByFrameKeyRow, error)
	FramesPublicOK(ctx context.Context, animeID int64) (bool, error)
}

const FramePrefix = "/media/frames/"

var frameName = regexp.MustCompile(`^[0-9a-f]{32}(-thumb)?\.webp$`)

func fillTitleFrames(c *echo.Context, d Deps, vf view.Flags, a *view.AnimePage) {
	a.Frames = nil
	if !vf.TitleFrames || d.Frames == nil || a == nil || a.ID == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
	defer cancel()
	items, err := d.Frames.PublicFrames(ctx, a.ID, a.Slug)
	if err != nil || len(items) == 0 {
		return
	}
	out := make([]view.TitleFrame, 0, len(items))
	for _, it := range items {
		out = append(out, view.TitleFrame{URL: it.URL, ThumbURL: it.ThumbURL, Alt: it.Alt})
	}
	a.Frames = out
}

func registerFrames(e *echo.Echo, vf view.Flags, d Deps) {
	if !vf.TitleFrames || d.FrameUploads == nil || d.Frames == nil {
		return
	}
	root := d.FrameUploads.Root
	e.GET(FramePrefix+"*", func(c *echo.Context) error {
		req := c.Request()
		name := strings.TrimPrefix(req.URL.Path, FramePrefix)
		if req.URL.RawPath != "" || !frameName.MatchString(name) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		key := strings.TrimSuffix(strings.TrimSuffix(name, frame.Ext), frame.ThumbSuf)
		if !frame.KeyRe.MatchString(key) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(req.Context(), d.QueryTimeout)
		defer cancel()
		row, err := d.Frames.AnimeByFrameKey(ctx, key)
		if err != nil {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if !staffSessionPresent(c, d) {
			if strings.HasPrefix(row.Slug, "demo-") {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			ok, err := d.Frames.FramesPublicOK(ctx, row.ID)
			if err != nil || !ok {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
		}
		f, err := root.Open(name)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		h := c.Response().Header()
		h.Set("Content-Type", "image/webp")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Cache-Control", "private, max-age=86400")
		h.Add("Vary", "Cookie")
		http.ServeContent(c.Response(), req, "", st.ModTime(), f)
		return nil
	})
}
