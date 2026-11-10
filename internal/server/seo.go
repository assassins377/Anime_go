package server

import (
	"encoding/xml"
	"net/http"

	"github.com/labstack/echo/v5"
)

// IndexablePaths — единственные индексируемые страницы (ADR 0001, решение по robots от 2026-10-30).
// Каталог, тайтлы и эпизоды за age gate не индексируются и в sitemap не попадают.
var IndexablePaths = []string{"/help", "/privacy", "/terms"}

type urlset struct {
	XMLName xml.Name `xml:"urlset"`
	XMLNS   string   `xml:"xmlns,attr"`
	URLs    []sitemapURL
}

type sitemapURL struct {
	XMLName xml.Name `xml:"url"`
	Loc     string   `xml:"loc"`
}

func registerSEO(e *echo.Echo, baseURL string) {
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8081"
	}
	e.GET("/robots.txt", func(c *echo.Context) error {
		body := "User-agent: *\n"
		for _, p := range IndexablePaths {
			body += "Allow: " + p + "$\n"
		}
		body += "Disallow: /\n\nSitemap: " + baseURL + "/sitemap.xml\n"
		c.Response().Header().Set("Cache-Control", "public, max-age=3600")
		return c.Blob(http.StatusOK, "text/plain; charset=utf-8", []byte(body))
	})
	e.GET("/sitemap.xml", func(c *echo.Context) error {
		s := urlset{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		for _, p := range IndexablePaths {
			s.URLs = append(s.URLs, sitemapURL{Loc: baseURL + p})
		}
		out, err := xml.MarshalIndent(s, "", "  ")
		if err != nil {
			return err
		}
		c.Response().Header().Set("Cache-Control", "public, max-age=3600")
		return c.Blob(http.StatusOK, "application/xml; charset=utf-8", append([]byte(xml.Header), out...))
	})
}
