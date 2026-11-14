package catalog

import (
	"strconv"

	"goanime/web/view"
)

var kindLabels = map[string]string{"tv": "ТВ-сериал", "movie": "Фильм", "ova": "OVA", "ona": "ONA"}
var sortLabels = map[string]string{"new": "Новые", "year": "По году", "title": "По названию", SortRating: "По оценкам"}

// BuildPage собирает DTO шаблона: опции фильтров и пагинацию (окно ±2 страницы).
// ratings — флаг ratings: пункт «По оценкам» только если он включён.
func BuildPage(action string, q Query, l view.Listing, ratings bool) view.CatalogPage {
	p := view.CatalogPage{Listing: l, Action: action, Q: q.Q, Page: q.Page, Searched: q.Q != ""}
	p.Heading = "Каталог"
	if action == "/search" {
		p.Heading = "Поиск"
	}
	for _, k := range KindValues {
		p.KindOptions = append(p.KindOptions, view.Option{Value: k, Label: kindLabels[k], Selected: k == q.Kind})
	}
	for _, s := range StatusValues {
		p.StatusOptions = append(p.StatusOptions, view.Option{Value: s, Label: view.ReleaseLabel(s), Selected: s == q.Status})
	}
	for _, s := range VisibleSorts(ratings) {
		p.SortOptions = append(p.SortOptions, view.Option{Value: s, Label: sortLabels[s], Selected: s == q.Sort})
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
			p.Pages = append(p.Pages, view.PageLink{Label: "← Назад", URL: link(q.Page - 1)})
		}
		for n := max(1, q.Page-2); n <= min(p.TotalPages, q.Page+2); n++ {
			p.Pages = append(p.Pages, view.PageLink{Label: strconv.Itoa(n), URL: link(n), Current: n == q.Page})
		}
		if q.Page < p.TotalPages {
			p.Pages = append(p.Pages, view.PageLink{Label: "Вперёд →", URL: link(q.Page + 1)})
		}
	}
	return p
}
