package server

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/manage"
	"goanime/internal/poster"
	"goanime/web/templates"
	"goanime/web/view"
)

// posterUploadPath — единственный маршрут с телом больше общего BodyLimit (ADR 0008).
var posterUploadPath = regexp.MustCompile(`^/admin/anime/[0-9]+/poster$`)

// posterBodyMax — файл + поля формы multipart.
const posterBodyMax = poster.MaxBytes + 64<<10

func isPosterUpload(c *echo.Context) bool {
	return c.Request().Method == http.MethodPost && posterUploadPath.MatchString(c.Request().URL.Path)
}

// posterLimit — до разбора формы (CSRF читает multipart): явный Content-Length больше лимита → 303 с сообщением,
// тело в любом случае ограничено MaxBytesReader.
func posterLimit(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		r := c.Request()
		if r.ContentLength > posterBodyMax {
			return c.Redirect(http.StatusSeeOther, strings.TrimSuffix(r.URL.Path, "/poster")+"?e=poster_big")
		}
		r.Body = http.MaxBytesReader(c.Response(), r.Body, posterBodyMax)
		return next(c)
	}
}

func registerAdminStage4(e *echo.Echo, k *adminKit,
	h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error),
	notFound func(error) error,
	redirect func(*echo.Context, string, string, string) error,
	reauth func(*echo.Context, string) (bool, error),
	loadAnime func(*echo.Context, int64) (view.AdminAnimeForm, error),
	animeForm func(*echo.Context, auth.Session, view.AdminAnimeForm) view.AdminAnimeForm,
	bar func(*echo.Context, auth.Session, string) view.AdminBar,
	page func(string) view.Page,
) {
	mc := k.d.AdminCatalog
	animePath := func(aid int64) string { return fmt.Sprintf("/admin/anime/%d", aid) }
	// rerender — карточка тайтла с ошибками блока связей (422).
	rerender := func(c *echo.Context, s auth.Session, aid int64, errs map[string]string, mod func(*view.AdminAnimeForm)) error {
		f, err := loadAnime(c, aid)
		if err != nil {
			return err
		}
		f.LinkErrors = errs
		if mod != nil {
			mod(&f)
		}
		return render(c, http.StatusUnprocessableEntity, templates.AdminAnimeForm(page(f.Title), animeForm(c, s, f)))
	}
	ids := func(vals []string) ([]int64, bool) {
		out := make([]int64, 0, len(vals))
		for _, v := range vals {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				return nil, false
			}
			out = append(out, n)
		}
		return out, true
	}

	e.POST("/admin/anime/:id/terms", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		fp, _ := c.FormValues()
		g, ok1 := ids(fp["genre"])
		st, ok2 := ids(fp["studio"])
		if !ok1 || !ok2 {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.SetTerms(ctx, k.actor(c, s), aid, g, st)
		var bad manage.Invalid
		if errors.As(err, &bad) {
			return rerender(c, s, aid, bad, nil)
		}
		if err != nil {
			return notFound(err)
		}
		return redirect(c, animePath(aid), "ok", "terms")
	}), k.mw...)

	e.POST("/admin/anime/:id/featured", h(func(c *echo.Context, s auth.Session) error {
		if k.d.Flags.Enabled("trending_auto") {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		v := strings.TrimSpace(c.FormValue("rank"))
		rank := 0
		if v != "" {
			if rank, err = strconv.Atoi(v); err != nil || rank < 1 || rank > 100 {
				return rerender(c, s, aid, map[string]string{"featured": "Позиция: от 1 до 100 (пусто — убрать из подборки)."}, nil)
			}
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.SetFeatured(ctx, k.actor(c, s), aid, rank)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return rerender(c, s, aid, bad, nil)
		case errors.Is(err, manage.ErrConflict):
			return redirect(c, animePath(aid), "e", "featured_taken")
		case err != nil:
			return notFound(err)
		}
		return redirect(c, animePath(aid), "ok", "featured")
	}), k.mw...)

	e.POST("/admin/anime/:id/relations", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		rel := c.FormValue("related")
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.AddRelation(ctx, k.actor(c, s), aid, rel, c.FormValue("kind"))
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return rerender(c, s, aid, bad, func(f *view.AdminAnimeForm) { f.RelSlug = rel })
		case errors.Is(err, manage.ErrConflict):
			return redirect(c, animePath(aid), "e", "related_dup")
		case errors.Is(err, manage.ErrSelf):
			return redirect(c, animePath(aid), "e", "related_self")
		case err != nil:
			return notFound(err)
		}
		return redirect(c, animePath(aid), "ok", "related")
	}), k.mw...)

	e.POST("/admin/anime/:id/relations/:rid/delete", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		rid, err := id(c, "rid")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		if err := mc.DeleteRelation(ctx, k.actor(c, s), aid, rid); err != nil {
			return notFound(err)
		}
		return redirect(c, animePath(aid), "ok", "unrelated")
	}), k.mw...)

	posterMW := append([]echo.MiddlewareFunc{posterLimit}, k.mw...)
	e.POST("/admin/anime/:id/poster", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		back := animePath(aid)
		if !mc.PostersEnabled() {
			return redirect(c, back, "e", "poster_off")
		}
		fh, err := c.FormFile("poster")
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return redirect(c, back, "e", "poster_big")
			}
			return redirect(c, back, "e", "poster_none")
		}
		f, err := fh.Open()
		if err != nil {
			return err
		}
		defer f.Close()
		img, err := poster.Process(f)
		switch {
		case errors.Is(err, poster.ErrFormat):
			return redirect(c, back, "e", "poster_format")
		case errors.Is(err, poster.ErrTooLarge):
			return redirect(c, back, "e", "poster_big")
		case errors.Is(err, poster.ErrTooSmall):
			return redirect(c, back, "e", "poster_small")
		case errors.Is(err, poster.ErrBusy):
			return redirect(c, back, "e", "poster_busy")
		case err != nil:
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		res, err := mc.SetPoster(ctx, k.actor(c, s), aid, img, int(fh.Size))
		if err != nil {
			return notFound(err)
		}
		view.SetUploadedPoster(res.Slug, res.Key)
		return redirect(c, back, "ok", "poster")
	}), posterMW...)

	e.POST("/admin/anime/:id/poster/delete", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		back := animePath(aid)
		if ok, err := reauth(c, back); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		slug, err := mc.DeletePoster(ctx, k.actor(c, s), aid)
		if errors.Is(err, manage.ErrNoChange) {
			return redirect(c, back, "e", "nochange")
		}
		if err != nil {
			return notFound(err)
		}
		view.SetUploadedPoster(slug, "")
		return redirect(c, back, "ok", "poster_deleted")
	}), k.mw...)

	// Справочники жанров и студий.
	for _, tk := range []struct {
		kind    manage.TermKind
		base    string
		title   string
		section string
	}{{manage.Genre, "/admin/genres", "Жанры", "genres"}, {manage.Studio, "/admin/studios", "Студии", "studios"}} {
		tk := tk
		show := func(c *echo.Context, s auth.Session, code int, t view.AdminTerms) error {
			ctx, cancel := k.timeout(c)
			defer cancel()
			terms, err := mc.Terms(ctx, tk.kind)
			if err != nil {
				return err
			}
			t.Bar, t.Base, t.Title = bar(c, s, tk.section), tk.base, tk.title
			if t.Notice == "" {
				t.Notice = adminNotices[c.QueryParam("ok")]
			}
			if t.Error == "" {
				t.Error = adminErrors[c.QueryParam("e")]
			}
			for _, x := range terms {
				t.Items = append(t.Items, view.AdminTerm{ID: x.ID, Slug: x.Slug, Name: x.Name, NameEn: x.NameEn, Uses: x.Uses})
			}
			return render(c, code, templates.AdminTerms(page(tk.title), t))
		}
		e.GET(tk.base, h(func(c *echo.Context, s auth.Session) error {
			return show(c, s, http.StatusOK, view.AdminTerms{})
		}), k.mw...)
		e.POST(tk.base, h(func(c *echo.Context, s auth.Session) error {
			slug, name, nameEn := c.FormValue("slug"), c.FormValue("name"), c.FormValue("name_en")
			ctx, cancel := k.timeout(c)
			defer cancel()
			_, err := mc.CreateTerm(ctx, k.actor(c, s), tk.kind, slug, name, nameEn)
			var bad manage.Invalid
			switch {
			case errors.As(err, &bad):
				return show(c, s, http.StatusUnprocessableEntity, view.AdminTerms{Errors: bad, Slug: slug, Name: name, NameEn: nameEn})
			case errors.Is(err, manage.ErrConflict):
				return show(c, s, http.StatusConflict, view.AdminTerms{Errors: map[string]string{"slug": "Такой слаг уже есть."}, Slug: slug, Name: name, NameEn: nameEn})
			case err != nil:
				return err
			}
			return redirect(c, tk.base, "ok", "created")
		}), k.mw...)
		e.POST(tk.base+"/:id", h(func(c *echo.Context, s auth.Session) error {
			tid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = mc.RenameTerm(ctx, k.actor(c, s), tk.kind, tid, c.FormValue("name"), c.FormValue("name_en"))
			var bad manage.Invalid
			if errors.As(err, &bad) {
				return show(c, s, http.StatusUnprocessableEntity, view.AdminTerms{Errors: bad, EditID: tid})
			}
			if err != nil {
				return notFound(err)
			}
			return redirect(c, tk.base, "ok", "renamed")
		}), k.mw...)
		e.POST(tk.base+"/:id/delete", h(func(c *echo.Context, s auth.Session) error {
			tid, err := id(c, "id")
			if err != nil {
				return err
			}
			if ok, err := reauth(c, tk.base); !ok {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = mc.DeleteTerm(ctx, k.actor(c, s), tk.kind, tid)
			if errors.Is(err, manage.ErrInUse) {
				return redirect(c, tk.base, "e", "in_use")
			}
			if err != nil {
				return notFound(err)
			}
			return redirect(c, tk.base, "ok", "deleted")
		}), k.mw...)
	}
}
