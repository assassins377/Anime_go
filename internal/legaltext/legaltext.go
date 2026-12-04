// Package legaltext — тексты /privacy и /terms (черновики) из встроенных Markdown-файлов.
//
// Источник правды — texts/*.md. Привязка каждого утверждения к коду и настройкам — docs/legal/privacy-terms-sync.md;
// при правке поведения сайта правятся оба файла. Заголовки h2/h3 получают якоря из явных {#id}
// (кириллические автоидентификаторы не годятся), оглавление строится из h2.
package legaltext

import (
	"bytes"
	"embed"
	"fmt"
	"html"
	"regexp"
	"strings"
	"sync"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
)

//go:embed texts/*.md
var files embed.FS

// ContactToken заменяется контактным адресом владельца (APP_CONTACT_EMAIL) или нейтральной фразой.
const ContactToken = "{{contact}}"

// NoContact — подстановка, когда APP_CONTACT_EMAIL не задан: адреса и обещаний «будет указан» в тексте нет.
const NoContact = "почте владельца сайта"

// Item — пункт оглавления.
type Item struct {
	ID    string
	Title string
}

// Doc — отрендеренный документ: безопасный HTML тела и оглавление по разделам h2.
type Doc struct {
	HTML string
	TOC  []Item
}

// placeholderRe — маркер «ЗАПОЛНИТЬ» (виден на странице; список для владельца — docs/legal/privacy-terms-sync.md).
var placeholderRe = regexp.MustCompile(`\[ЗАПОЛНИТЬ:[^\]]*\]`)

// Kinds — допустимые страницы.
var Kinds = []string{"privacy", "terms"}

var (
	once   sync.Once
	md     goldmark.Markdown
	policy *bluemonday.Policy
	h2Re   = regexp.MustCompile(`<h2 id="([a-z0-9][a-z0-9-]*)">(.*?)</h2>`)
	tagRe  = regexp.MustCompile(`<[^>]*>`)
)

func initRenderer() {
	once.Do(func() {
		md = goldmark.New(
			goldmark.WithParserOptions(parser.WithAttribute()),
			goldmark.WithRendererOptions(gmhtml.WithXHTML()), // Unsafe выключен: сырой HTML из источника не исполняется
		)
		p := bluemonday.NewPolicy()
		p.AllowElements("p", "br", "hr", "em", "strong", "ul", "ol", "li", "code", "h2", "h3", "a")
		p.AllowAttrs("id").Matching(regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)).OnElements("h2", "h3")
		p.AllowURLSchemes("https", "mailto")
		p.AllowRelativeURLs(true)
		p.AllowAttrs("href").OnElements("a")
		p.RequireNoFollowOnLinks(false)
		policy = p
	})
}

// Source — сырой Markdown (для тестов и docs-проверок).
func Source(kind string) (string, error) {
	b, err := files.ReadFile("texts/" + kind + ".md")
	if err != nil {
		return "", fmt.Errorf("legaltext: нет текста %q: %w", kind, err)
	}
	return string(b), nil
}

// Placeholders — все маркеры [ЗАПОЛНИТЬ: …] документа в порядке появления.
func Placeholders(kind string) ([]string, error) {
	src, err := Source(kind)
	if err != nil {
		return nil, err
	}
	return placeholderRe.FindAllString(src, -1), nil
}

// Render подставляет контакт и возвращает безопасный HTML. contact — проверенный адрес почты или пусто.
func Render(kind, contact string) (Doc, error) {
	src, err := Source(kind)
	if err != nil {
		return Doc{}, err
	}
	repl := NoContact
	if c := strings.TrimSpace(contact); c != "" && !strings.ContainsAny(c, "<>[]() \r\n\t\"") {
		repl = "[" + c + "](mailto:" + c + ")"
	}
	src = strings.ReplaceAll(src, ContactToken, repl)
	initRenderer()
	var buf bytes.Buffer
	if err := md.Convert([]byte(strings.ReplaceAll(src, "\x00", "")), &buf); err != nil {
		return Doc{}, fmt.Errorf("legaltext: %s: %w", kind, err)
	}
	out := strings.TrimSpace(policy.Sanitize(buf.String()))
	var toc []Item
	for _, m := range h2Re.FindAllStringSubmatch(out, -1) {
		toc = append(toc, Item{ID: m[1], Title: html.UnescapeString(strings.TrimSpace(tagRe.ReplaceAllString(m[2], "")))})
	}
	return Doc{HTML: out, TOC: toc}, nil
}
