package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/i18n"
	"goanime/web/templates"
	"goanime/web/view"
)

const pwaPublicCache = "public, max-age=60, must-revalidate"

// setPWAPublicCache ставит короткий публичный кэш на гостевые ответы каталога/тайтла,
// только если Cache-Control ещё пуст (не перезаписывает private/no-store вошедшего,
// главную с trending_auto и страницы серий). Service worker кэширует только public без Set-Cookie (ADR 0048).
func setPWAPublicCache(c *echo.Context, pwa bool) {
	if !pwa {
		return
	}
	h := c.Response().Header()
	if h.Get("Cache-Control") != "" {
		return
	}
	h.Set("Cache-Control", pwaPublicCache)
	addVaryCookie(c)
}

func pwaNoindex(c *echo.Context) {
	c.Response().Header().Set("X-Robots-Tag", "noindex")
}

func registerPWA(e *echo.Echo, vf view.Flags, d Deps) {
	if !vf.PWA {
		return
	}
	swSrc, _ := os.ReadFile(filepath.Join(d.StaticDir, "sw.js"))
	version := pwaCacheVersion(swSrc, view.AssetVersion, view.PWAVersion)
	precache, _ := json.Marshal(pwaPrecacheURLs())
	swBody := strings.ReplaceAll(string(swSrc), "__CACHE_VERSION__", version)
	swBody = strings.ReplaceAll(swBody, "__PRECACHE__", string(precache))

	e.GET("/offline", func(c *echo.Context) error {
		pwaNoindex(c)
		c.Response().Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
		addVaryCookie(c)
		lang := offlineLang(c)
		req := c.Request()
		c.SetRequest(req.WithContext(i18n.With(req.Context(), lang, "/offline")))
		return render(c, http.StatusOK, templates.Offline(view.Page{
			Title:       lt(c, "page.offline"),
			Flags:       vf,
			Description: lt(c, "meta.offline"),
		}))
	})
	e.GET("/manifest.webmanifest", func(c *echo.Context) error {
		pwaNoindex(c)
		c.Response().Header().Set("Cache-Control", "public, max-age=300, must-revalidate")
		addVaryCookie(c)
		lang := string(i18n.LangFrom(c.Request().Context()))
		body, err := json.Marshal(pwaManifest(lang))
		if err != nil {
			return err
		}
		return c.Blob(http.StatusOK, "application/manifest+json; charset=utf-8", body)
	})
	e.GET("/sw.js", func(c *echo.Context) error {
		pwaNoindex(c)
		c.Response().Header().Set("Cache-Control", "max-age=0, must-revalidate")
		if swBody == "" {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		return c.Blob(http.StatusOK, "application/javascript; charset=utf-8", []byte(swBody))
	})
}

func offlineLang(c *echo.Context) i18n.Lang {
	if hl := c.QueryParam("hl"); hl == "ru" || hl == "en" {
		return i18n.Parse(hl)
	}
	return i18n.LangFrom(c.Request().Context())
}

func pwaCacheVersion(sw []byte, cssVer, jsVer string) string {
	h := sha256.New()
	_, _ = h.Write(sw)
	_, _ = h.Write([]byte(cssVer))
	_, _ = h.Write([]byte(jsVer))
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func pwaPrecacheURLs() []string {
	return []string{
		"/offline?hl=ru",
		"/offline?hl=en",
		view.CSSURL(),
		view.PWAJS(),
		"/static/favicon.svg",
		"/static/icons/icon-192.png",
		"/static/icons/icon-512.png",
		"/static/icons/icon-192-maskable.png",
		"/static/icons/icon-512-maskable.png",
		"/static/icons/apple-touch-icon.png",
	}
}

func pwaManifest(lang string) map[string]any {
	if lang != "en" {
		lang = "ru"
	}
	icon := func(src, sizes, purpose string) map[string]string {
		return map[string]string{"src": src, "sizes": sizes, "type": "image/png", "purpose": purpose}
	}
	return map[string]any{
		"name":             "Hentaiplus",
		"short_name":       "Hentaiplus",
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"theme_color":      "#111111",
		"background_color": "#ffffff",
		"lang":             lang,
		"icons": []map[string]string{
			icon("/static/icons/icon-192.png", "192x192", "any"),
			icon("/static/icons/icon-512.png", "512x512", "any"),
			icon("/static/icons/icon-192-maskable.png", "192x192", "maskable"),
			icon("/static/icons/icon-512-maskable.png", "512x512", "maskable"),
		},
	}
}
