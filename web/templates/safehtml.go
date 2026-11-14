package templates

import "github.com/a-h/templ"

// SafeMarkdownHTML отдаёт HTML тела статьи после Markdown-санитайзера (ADR 0034).
func SafeMarkdownHTML(html string) templ.Component {
	return templ.Raw(html) // check-rules:allow HTML после Markdown-санитайзера, ADR 0034
}
