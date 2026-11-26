package server

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/frame"
	"goanime/internal/manage"
)

var frameUploadPath = regexp.MustCompile(`^/admin/anime/[0-9]+/frames$`)

const frameBodyMax = frame.MaxBytes + 64<<10

func frameLimit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		if r.ContentLength > frameBodyMax {
			return c.Redirect(http.StatusSeeOther, strings.TrimSuffix(r.URL.Path, "/frames")+"?e=frame_big")
		}
		r.Body = http.MaxBytesReader(c.Response(), r.Body, frameBodyMax)
		return next(c)
	}
}

func registerAdminFrames(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	notFound func(error) error,
	redirect func(*echo.Context, string, string, string) error,
	confirmDelete func(*echo.Context, auth.Session, string, string, int64, string) (bool, error),
) {
	if !k.d.Flags.Enabled("title_frames") {
		return
	}
	mc := k.d.AdminCatalog
	animePath := func(aid int64) string { return "/admin/anime/" + strconv.FormatInt(aid, 10) }

	frameMW := append([]echo.MiddlewareFunc{frameLimit}, k.mw...)
	e.POST("/admin/anime/:id/frames", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		back := animePath(aid)
		if !mc.FramesEnabled() {
			return redirect(c, back, "e", "frame_off")
		}
		fh, err := c.FormFile("frame")
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return redirect(c, back, "e", "frame_big")
			}
			return redirect(c, back, "e", "frame_none")
		}
		alt, err := frame.SanitizeAlt(c.FormValue("alt"))
		if err != nil {
			return redirect(c, back, "e", "frame_alt")
		}
		f, err := fh.Open()
		if err != nil {
			return err
		}
		defer f.Close()
		img, err := frame.Process(f)
		switch {
		case errors.Is(err, frame.ErrFormat):
			return redirect(c, back, "e", "frame_format")
		case errors.Is(err, frame.ErrTooLarge):
			return redirect(c, back, "e", "frame_big")
		case errors.Is(err, frame.ErrTooSmall):
			return redirect(c, back, "e", "frame_small")
		case errors.Is(err, frame.ErrBusy):
			return redirect(c, back, "e", "frame_busy")
		case err != nil:
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		_, err = mc.AddFrame(ctx, k.actor(c, s), aid, img.Full, img.Thumb, alt)
		switch {
		case errors.Is(err, frame.ErrDemo):
			return redirect(c, back, "e", "frame_demo")
		case errors.Is(err, frame.ErrFull):
			return redirect(c, back, "e", "frame_full")
		case err != nil:
			return notFound(err)
		}
		return redirect(c, back, "ok", "frame")
	}), frameMW...)

	e.POST("/admin/anime/:id/frames/:fid/move", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		fid, err := id(c, "fid")
		if err != nil {
			return err
		}
		back := animePath(aid)
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.MoveFrame(ctx, k.actor(c, s), aid, fid, c.FormValue("dir"))
		if errors.Is(err, manage.ErrNoChange) {
			return redirect(c, back, "e", "nochange")
		}
		if err != nil {
			return notFound(err)
		}
		return redirect(c, back, "ok", "frame_moved")
	}), k.mw...)

	e.POST("/admin/anime/:id/frames/:fid/delete", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		fid, err := id(c, "fid")
		if err != nil {
			return err
		}
		back := animePath(aid)
		if ok, err := confirmDelete(c, s, auth.ActionFrameDelete, auth.TargetAnimeFrame, fid, back); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		if err := mc.DeleteFrame(ctx, k.actor(c, s), aid, fid); err != nil {
			return notFound(err)
		}
		return redirect(c, back, "ok", "frame_deleted")
	}), k.mw...)

}
