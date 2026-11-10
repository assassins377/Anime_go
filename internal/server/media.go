package server

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/labstack/echo/v5"
)

// PosterPrefix — URL постеров. Файлы отдаёт приложение за ageGate (ADR 0001), не Caddy.
const PosterPrefix = "/media/posters/"

// posterName — только плоское имя «slug.ext»: без каталогов, «..», точек в начале и кодированных разделителей.
var posterName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*\.(webp|avif|jpg|jpeg|png)$`)

var posterTypes = map[string]string{".webp": "image/webp", ".avif": "image/avif", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png"}

// registerPosters: GET /media/posters/<slug>.<ext> из dir через os.Root (симлинки за пределы dir не открываются).
// Пустой dir — маршрут отдаёт 404.
// uploads — каталог постеров из админки: имена <32 hex>.webp (ADR 0008), ищутся только там.
// Для .webp, которого ещё нет (постер до перехода на WebP), отдаётся <ключ>.jpg с image/jpeg.
var uploadedName = regexp.MustCompile(`^[0-9a-f]{32}\.(webp|jpg)$`)

func registerPosters(e *echo.Echo, dir string, uploads *os.Root) {
	var root *os.Root
	if dir != "" {
		if r, err := os.OpenRoot(dir); err == nil {
			root = r
		}
	}
	e.GET(PosterPrefix+"*", func(c *echo.Context) error {
		req := c.Request()
		name := strings.TrimPrefix(req.URL.Path, PosterPrefix)
		// RawPath задаётся, только если в пути были экранированные символы — для имени постера они не нужны.
		src := root
		if uploadedName.MatchString(name) {
			src = uploads
		}
		if src == nil || req.URL.RawPath != "" || !posterName.MatchString(name) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		f, err := src.Open(name)
		if err != nil && src == uploads && errors.Is(err, fs.ErrNotExist) && path.Ext(name) == ".webp" {
			name = strings.TrimSuffix(name, ".webp") + ".jpg"
			f, err = src.Open(name)
		}
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
				return echo.NewHTTPError(http.StatusNotFound, "")
			}
			return echo.NewHTTPError(http.StatusNotFound, "") // в т.ч. выход симлинка за корень
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		h := c.Response().Header()
		h.Set("Content-Type", posterTypes[path.Ext(name)])
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		// private + Vary: Cookie — общие кэши не отдают постер без подтверждения возраста.
		h.Set("Cache-Control", "private, max-age=86400")
		h.Add("Vary", "Cookie")
		http.ServeContent(c.Response(), req, "", st.ModTime(), f) // ETag нет: Last-Modified, If-Modified-Since, Range
		return nil
	})
}

// isNavigation — запрос открытия страницы (адресная строка/ссылка), а не загрузка ресурса.
// Правило: Sec-Fetch-Dest=document; без Sec-Fetch-Dest — Accept содержит text/html.
func isNavigation(r *http.Request) bool {
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" {
		return d == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}
