package templates

import (
	"context"

	"goanime/web/view"
)

// headerViewer — имя зрителя для ссылки «Аккаунт» в шапке: из страницы или из контекста запроса.
func headerViewer(ctx context.Context, p view.Page) string {
	if p.Viewer != "" {
		return p.Viewer
	}
	return view.ViewerName(ctx)
}
