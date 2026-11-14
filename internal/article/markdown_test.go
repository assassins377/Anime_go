package article

import (
	"strings"
	"testing"
)

func TestRenderMarkdownBasic(t *testing.T) {
	h := RenderMarkdown("Привет **мир** и *курсив*.\n\n- пункт\n\n[сайт](https://example.org)")
	for _, w := range []string{"<strong>мир</strong>", "<em>курсив</em>", "<li>", `href="https://example.org"`} {
		if !strings.Contains(h, w) {
			t.Errorf("нет %q в %s", w, h)
		}
	}
}

func TestRenderMarkdownNoRawHTML(t *testing.T) {
	payloads := []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`<iframe src="https://evil.example">`,
		`[xss](javascript:alert(1))`,
		`[xss](data:text/html;base64,PHNjcmlwdD5hbGVydCgxKTwvc2NyaXB0Pg==)`,
		`<a href="javascript:alert(1)">x</a>`,
		"```\n</pre><script>alert(1)</script>\n```",
		`<svg onload=alert(1)>`,
	}
	for _, p := range payloads {
		h := RenderMarkdown(p)
		low := strings.ToLower(h)
		if strings.Contains(low, "<script") || strings.Contains(low, "javascript:") ||
			strings.Contains(low, "onerror") || strings.Contains(low, "onload") ||
			strings.Contains(low, "<iframe") || strings.Contains(low, "<svg") ||
			strings.Contains(low, "data:text/html") {
			t.Errorf("утечка для %q: %s", p, h)
		}
	}
}

func TestRenderMarkdownStripsNul(t *testing.T) {
	h := RenderMarkdown("ok\x00<script>alert(1)</script>")
	if strings.Contains(strings.ToLower(h), "<script") {
		t.Fatal(h)
	}
}
