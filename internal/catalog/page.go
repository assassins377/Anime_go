package catalog

import (
	"context"
	"strconv"

	"goanime/internal/i18n"
	"goanime/web/view"
)

// BuildPage собирает DTO шаблона: опции фильтров и пагинацию (окно ±2 страницы).
// ratings / popular — флаги: пункты «По оценкам» и «По популярности» только если включены.
func BuildPage(ctx context.Context, action string, q Query, l view.Listing, ratings, popular bool) view.CatalogPage {
	p := view.CatalogPage{Listing: l, Action: action, Q: q.Q, Page: q.Page, Searched: q.Q != ""}
	p.Heading = i18n.T(ctx, "page.catalog")
	if action == "/search" {
		p.Heading = i18n.T(ctx, "page.search")
	}
	for _, k := range KindValues {
		p.KindOptions = append(p.KindOptions, view.Option{Value: k, Label: view.KindLabel(ctx, k), Selected: k == q.Kind})
	}
	for _, s := range StatusValues {
		p.StatusOptions = append(p.StatusOptions, view.Option{Value: s, Label: view.ReleaseLabel(ctx, s), Selected: s == q.Status})
	}
	for _, s := range VisibleSorts(ratings, popular) {
		p.SortOptions = append(p.SortOptions, view.Option{Value: s, Label: i18n.T(ctx, "sort."+s), Selected: s == q.Sort})
	}
	for _, o := range l.YearOptions {
		p.YearFromOptions = append(p.YearFromOptions, view.Option{Value: o.Value, Label: o.Label, Selected: q.YearFrom != 0 && o.Value == strconv.Itoa(q.YearFrom)})
		p.YearToOptions = append(p.YearToOptions, view.Option{Value: o.Value, Label: o.Label, Selected: q.YearTo != 0 && o.Value == strconv.Itoa(q.YearTo)})
	}
	p.TotalPages = min((l.Total+q.Limit()-1)/q.Limit(), MaxPage)
	link := func(n int) string {
		v := q.Values(n)
		if len(v) == 0 {
			return action
		}
		return action + "?" + v.Encode()
	}
	if p.TotalPages > 1 {
		if q.Page > 1 {
			p.Pages = append(p.Pages, view.PageLink{Label: i18n.T(ctx, "pager.prev"), URL: link(q.Page - 1)})
		}
		for n := max(1, q.Page-2); n <= min(p.TotalPages, q.Page+2); n++ {
			p.Pages = append(p.Pages, view.PageLink{Label: strconv.Itoa(n), URL: link(n), Current: n == q.Page})
		}
		if q.Page < p.TotalPages {
			p.Pages = append(p.Pages, view.PageLink{Label: i18n.T(ctx, "pager.next"), URL: link(q.Page + 1)})
		}
	}
	return p
}
