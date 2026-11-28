package server

import (
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
)

// adminRouteCaps — право для каждого маршрута админки с повышенной сессией (ADR 0027). Проверяется в
// withMFA на каждом запросе по шаблону маршрута Echo (c.Path()) и методу; маршрут без записи —
// только Admin (CapStaff, fail-closed). TestAdminRouteCapsComplete сверяет таблицу с зарегистрированными
// маршрутами, docs/route-matrix.md — столбец «Доступ».
var adminRouteCaps = map[string]auth.Capability{
	// Каталог и эпизоды.
	"GET /admin":                                  auth.CapContent,
	"GET /admin/anime/new":                        auth.CapContent,
	"POST /admin/anime":                           auth.CapContent,
	"GET /admin/anime/:id":                        auth.CapContent,
	"POST /admin/anime/:id":                       auth.CapContent,
	"POST /admin/anime/:id/publish":               auth.CapContent,
	"POST /admin/anime/:id/unpublish":             auth.CapContent,
	"POST /admin/anime/:id/delete":                auth.CapContent,
	"POST /admin/anime/:id/episodes":              auth.CapContent,
	"GET /admin/episodes/:id":                     auth.CapContent,
	"POST /admin/episodes/:id":                    auth.CapContent,
	"POST /admin/episodes/:id/publish":            auth.CapContent,
	"POST /admin/episodes/:id/unpublish":          auth.CapContent,
	"POST /admin/episodes/:id/delete":             auth.CapContent,
	"POST /admin/anime/:id/terms":                 auth.CapContent,
	"POST /admin/anime/:id/featured":              auth.CapContent,
	"POST /admin/anime/:id/relations":             auth.CapContent,
	"POST /admin/anime/:id/relations/:rid/delete": auth.CapContent,
	"POST /admin/anime/:id/poster":                auth.CapContent,
	"POST /admin/anime/:id/poster/delete":         auth.CapContent,
	"POST /admin/anime/:id/frames":                auth.CapContent,
	"POST /admin/anime/:id/frames/:fid/move":      auth.CapContent,
	"POST /admin/anime/:id/frames/:fid/delete":    auth.CapContent,
	"GET /admin/genres":                           auth.CapContent,
	"POST /admin/genres":                          auth.CapContent,
	"POST /admin/genres/:id":                      auth.CapContent,
	"POST /admin/genres/:id/delete":               auth.CapContent,
	"GET /admin/studios":                          auth.CapContent,
	"POST /admin/studios":                         auth.CapContent,
	"POST /admin/studios/:id":                     auth.CapContent,
	"POST /admin/studios/:id/delete":              auth.CapContent,
	"GET /admin/audit":                            auth.CapContent,
	"GET /admin/stats":                            auth.CapContent,
	"GET /admin/stats.csv":                        auth.CapContent,
	"GET /admin/anime/:id/stats.csv":              auth.CapContent,
	"GET /admin/media":                            auth.CapContent,
	"POST /admin/media/jobs/:id/retry":            auth.CapContent,
	"POST /admin/media/jobs/:id/cancel":           auth.CapContent,
	"GET /admin/feedback":                         auth.CapContent,
	"GET /admin/feedback/:id":                     auth.CapContent,
	"POST /admin/feedback/:id/state":              auth.CapContent,
	"POST /admin/feedback/:id/note":               auth.CapContent,
	"POST /admin/feedback/:id/reply":              auth.CapContent,
	// Статьи — только Admin (ADR 0034).
	"GET /admin/articles":                             auth.CapArticles,
	"GET /admin/articles/new":                         auth.CapArticles,
	"POST /admin/articles":                            auth.CapArticles,
	"GET /admin/articles/:id":                         auth.CapArticles,
	"POST /admin/articles/:id":                        auth.CapArticles,
	"POST /admin/articles/:id/publish":                auth.CapArticles,
	"POST /admin/articles/:id/schedule":               auth.CapArticles,
	"POST /admin/articles/:id/archive":                auth.CapArticles,
	"POST /admin/articles/:id/draft":                  auth.CapArticles,
	"GET /admin/articles/:id/revisions":               auth.CapArticles,
	"GET /admin/articles/:id/revisions/:rid":          auth.CapArticles,
	"POST /admin/articles/:id/revisions/:rid/restore": auth.CapArticles,
	"GET /admin/article-comments":                     auth.CapModeration,
	"POST /admin/article-comments/:id/hide":           auth.CapModeration,
	"POST /admin/article-comments/:id/unhide":         auth.CapModeration,
	"POST /admin/article-comments/:id/delete":         auth.CapModeration,
	"GET /admin/episode-comments":                     auth.CapModeration,
	"POST /admin/episode-comments/:id/hide":           auth.CapModeration,
	"POST /admin/episode-comments/:id/unhide":         auth.CapModeration,
	"POST /admin/episode-comments/:id/delete":         auth.CapModeration,
	"GET /admin/reports":                              auth.CapModeration,
	"GET /admin/reports/:id":                          auth.CapModeration,
	"POST /admin/reports/:id/resolve":                 auth.CapModeration,
	"POST /admin/reports/:id/reject":                  auth.CapModeration,
	"GET /admin/sanctions":                            auth.CapModeration,
	"GET /admin/sanctions/new":                        auth.CapModeration,
	"POST /admin/sanctions":                           auth.CapModeration,
	"GET /admin/sanctions/:id":                        auth.CapModeration,
	"POST /admin/sanctions/:id/revoke":                auth.CapModeration,
	"GET /admin/appeals":                              auth.CapModeration,
	"GET /admin/appeals/:id":                          auth.CapModeration,
	"POST /admin/appeals/:id/approve":                 auth.CapModeration,
	"POST /admin/appeals/:id/reject":                  auth.CapModeration,
	"GET /admin/passkeys":                             auth.CapContent,
	"POST /admin/passkeys/options":                    auth.CapContent,
	"POST /admin/passkeys":                            auth.CapContent,
	"POST /admin/passkeys/:id/revoke":                 auth.CapContent,
	// Права на материал: запись (в состоянии pending; approved — ещё и CapRightsApprove в обработчике),
	// отклонение и отзыв — модератору можно; подтверждение — только Admin.
	"GET /admin/anime/:id/rights":    auth.CapContent,
	"POST /admin/anime/:id/rights":   auth.CapContent,
	"POST /admin/rights/:id/reject":  auth.CapContent,
	"POST /admin/rights/:id/revoke":  auth.CapContent,
	"POST /admin/rights/:id/approve": auth.CapRightsApprove,
	// Учётки зрителей — только Admin.
	"GET /admin/viewers":                      auth.CapViewers,
	"POST /admin/viewers/invites":             auth.CapViewers,
	"POST /admin/viewers/invites/:id/revoke":  auth.CapViewers,
	"POST /admin/viewers/:id/disable":         auth.CapViewers,
	"POST /admin/viewers/:id/enable":          auth.CapViewers,
	"POST /admin/viewers/:id/sessions/revoke": auth.CapViewers,
	// Публичные профили — Admin и модератор (CapModeration, ADR 0054).
	"GET /admin/profiles":                   auth.CapModeration,
	"POST /admin/profiles/:id/name/clear":   auth.CapModeration,
	"POST /admin/profiles/:id/bio/clear":    auth.CapModeration,
	"POST /admin/profiles/:id/avatar/clear": auth.CapModeration,
	// Премодерация аватаров — Admin и модератор (CapModeration, ADR 0076).
	"GET /admin/avatars":              auth.CapModeration,
	"GET /admin/avatars/pending/:key": auth.CapModeration,
	"POST /admin/avatars/:id/approve": auth.CapModeration,
	"POST /admin/avatars/:id/reject":  auth.CapModeration,
	// Персонал — только Admin.
	"GET /admin/staff":                   auth.CapStaff,
	"POST /admin/staff":                  auth.CapStaff,
	"POST /admin/staff/:id/disable":      auth.CapStaff,
	"POST /admin/staff/:id/enable":       auth.CapStaff,
	"GET /admin/staff/roles":             auth.CapStaff,
	"POST /admin/staff/:id/grant-admin":  auth.CapStaff,
	"POST /admin/staff/:id/revoke-admin": auth.CapStaff,
	"POST /admin/action-passkey/options": auth.CapContent, // модератор — только anime/episode.delete (ADR 0069), проверка в обработчике
}

// routeCap — право маршрута запроса; нет в таблице — CapStaff (только Admin).
func routeCap(c *echo.Context) auth.Capability {
	if v, ok := adminRouteCaps[c.Request().Method+" "+c.Path()]; ok {
		return v
	}
	return auth.CapStaff
}

// forbidRole — роль сессии не имеет права маршрута: 403 без деталей, предупреждение в лог (без токенов).
func forbidRole(c *echo.Context, s auth.Session, cp auth.Capability) error {
	slog.Warn("admin forbidden by role", "role", s.Role, "cap", string(cp), "route", c.Request().Method+" "+c.Path())
	return echo.NewHTTPError(http.StatusForbidden, "")
}
