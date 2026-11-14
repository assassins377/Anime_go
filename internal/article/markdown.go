package article

import (
	"bytes"
	"regexp"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
)

// Сырой HTML из исходника не включаем (Unsafe выключен в goldmark).
// Результат дополнительно пропускается через allowlist (XSS).

var (
	mdOnce sync.Once
	md     goldmark.Markdown
	policy *bluemonday.Policy
	nul    = regexp.MustCompile(`\x00`)
)

func initMarkdown() {
	mdOnce.Do(func() {
		md = goldmark.New(
			goldmark.WithExtensions(extension.NewTypographer(), extension.Linkify),
			goldmark.WithParserOptions(parser.WithAutoHeadingID()),
			goldmark.WithRendererOptions(html.WithHardWraps(), html.WithXHTML()),
		)
		p := bluemonday.NewPolicy()
		p.AllowElements("p", "br", "hr", "em", "strong", "blockquote", "ul", "ol", "li", "code", "pre", "h2", "h3", "h4", "a")
		p.AllowAttrs("id").Matching(regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)).OnElements("h2", "h3", "h4")
		p.AllowURLSchemes("http", "https", "mailto")
		p.AllowAttrs("href").OnElements("a")
		p.AllowStandardURLs()
		p.RequireNoFollowOnLinks(false)
		policy = p
	})
}

// RenderMarkdown превращает Markdown в безопасный HTML. Сырой HTML из текста не исполняется.
func RenderMarkdown(src string) string {
	initMarkdown()
	src = nul.ReplaceAllString(src, "")
	src = strings.ReplaceAll(src, "\r\n", "\n")
	var buf bytes.Buffer
	if err := md.Convert([]byte(src), &buf); err != nil {
		return ""
	}
	return strings.TrimSpace(policy.Sanitize(buf.String()))
}
