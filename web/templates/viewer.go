package templates

import (
	"context"

	"goanime/internal/i18n"
	"goanime/web/view"
)

// headerViewer — имя зрителя для ссылки «Аккаунт» в шапке: из страницы или из контекста запроса.
func headerViewer(ctx context.Context, p view.Page) string {
	if p.Viewer != "" {
		return p.Viewer
	}
	return view.ViewerName(ctx)
}

func notifBellAria(ctx context.Context, n int) string {
	if n > 0 {
		return i18n.T(ctx, "nav.notifications_unread", n)
	}
	return i18n.T(ctx, "nav.notifications")
}
