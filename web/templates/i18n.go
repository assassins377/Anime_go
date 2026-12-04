package templates

import (
	"context"
	"strings"

	"goanime/internal/i18n"
	"goanime/web/view"
)

func msg(ctx context.Context, key string, args ...any) string {
	return i18n.T(ctx, key, args...)
}

func htmlLang(ctx context.Context) string {
	return i18n.LangFrom(ctx).HTML()
}

func isEN(ctx context.Context) bool {
	return i18n.LangFrom(ctx) == i18n.EN
}

func returnPath(ctx context.Context) string {
	return i18n.ReturnPath(ctx)
}

func pageDesc(ctx context.Context, p view.Page) string {
	d := strings.Join(strings.Fields(p.Description), " ")
	if d == "" {
		return i18n.T(ctx, "meta.default", p.Title)
	}
	if r := []rune(d); len(r) > 160 {
		d = strings.TrimRight(string(r[:157]), " ,.;:—-") + "…"
	}
	return d
}
