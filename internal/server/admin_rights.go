package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminRights — записи прав на материал (ADR 0015; реализует manage.Service). nil — раздела нет,
// но публикация и просмотр всё равно проверяют права в БД.
type AdminRights interface {
	Rights(ctx context.Context, animeID int64) ([]db.AdminListRightsRow, error)
	CreateRights(ctx context.Context, a manage.Actor, animeID int64, in manage.RightsInput) (int64, error)
	SetRightsState(ctx context.Context, a manage.Actor, id int64, t manage.RightsTransition, reason string) (int64, error)
}

var (
	rightsBasisLabels = map[string]string{"own": "Собственный материал", "licensed": "Лицензия"}
	rightsStateLabels = map[string]string{"pending": "ожидает подтверждения", "approved": "подтверждено", "revoked": "отозвано", "rejected": "отклонено"}
	rightsUseLabels   = map[string]string{"stream": "просмотр онлайн", "download": "скачивание", "promo": "промо"}
)

func rightsRow(r db.AdminListRightsRow) view.AdminRightsRow {
	it := view.AdminRightsRow{ID: r.ID, Scope: "весь тайтл", Basis: rightsBasisLabels[r.Basis], Holder: r.Holder, ContractRef: r.ContractRef,
		Territories: r.Territories, StateLabel: rightsStateLabels[r.State], Note: r.Note, Reason: r.StateReason,
		CanApprove: r.State == "pending", CanRevoke: r.State == "approved"}
	if r.EpisodeNumber.Valid {
		it.Scope = fmt.Sprintf("эпизод %d", r.EpisodeNumber.Int32)
	}
	var uses []string
	for _, u := range strings.Split(r.Uses, ",") {
		uses = append(uses, rightsUseLabels[u])
	}
	it.Uses = strings.Join(uses, ", ")
	it.Period = "с " + r.ValidFrom.Time.Format("2006-01-02")
	if r.ValidUntil.Valid {
		it.Period += " по " + r.ValidUntil.Time.Format("2006-01-02")
	} else {
		it.Period += ", бессрочно"
	}
	switch {
	case r.Expired:
		it.StateLabel = "срок истёк"
	case r.NotYet:
		it.StateLabel = "подтверждено, ещё не действует"
	case r.State == "approved":
		it.Active = true
	}
	return it
}

func registerAdminRights(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error), notFound func(error) error, redirect func(*echo.Context, string, string, string) error,
	reauth func(*echo.Context, string) (bool, error), bar func(*echo.Context, auth.Session, string) view.AdminBar, page func(string) view.Page) {
	ar, mc := k.d.AdminRights, k.d.AdminCatalog
	if ar == nil {
		return
	}
	show := func(c *echo.Context, s auth.Session, aid int64, code int, f view.AdminRightsForm, bad map[string]string) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		a, _, err := mc.Anime(ctx, aid)
		if err != nil {
			return notFound(err)
		}
		rows, err := ar.Rights(ctx, aid)
		if err != nil {
			return err
		}
		m := view.AdminRights{Bar: bar(c, s, "anime"), Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")],
			AnimeID: aid, AnimeTitle: a.Title, Form: f, Errors: bad,
			Bases: optionList(manage.RightsBases, rightsBasisLabels), States: optionList(manage.RightsNewStates, rightsStateLabels)}
		// Модератор (ADR 0027): без подтверждения прав — только состояние «ожидает», кнопки «Подтвердить» нет.
		if !m.Bar.CanApproveRights {
			m.States = optionList([]string{"pending"}, rightsStateLabels)
			if m.Form.State != "pending" {
				m.Form.State = "pending"
			}
		}
		for _, r := range rows {
			it := rightsRow(r)
			it.CanApprove = it.CanApprove && m.Bar.CanApproveRights
			m.Items = append(m.Items, it)
		}
		return render(c, code, templates.AdminRightsPage(page("Права: "+a.Title), m))
	}
	e.GET("/admin/anime/:id/rights", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		return show(c, s, aid, http.StatusOK, view.AdminRightsForm{Basis: "own", State: "approved", Territories: "WW", Uses: map[string]bool{"stream": true}}, nil)
	}), k.mw...)
	e.POST("/admin/anime/:id/rights", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		// ADR 0021: запись сразу в состоянии «подтверждено» открывает публикацию и просмотр — как approve, с кодом.
		if c.FormValue("state") == "approved" {
			// ADR 0027: это подтверждение прав — только Admin (до проверки кода: отказ не расходует код).
			if !auth.Can(s.Role, auth.CapRightsApprove) {
				return forbidRole(c, s, auth.CapRightsApprove)
			}
			if ok, err := reauth(c, fmt.Sprintf("/admin/anime/%d/rights", aid)); !ok {
				return err
			}
		}
		fv, _ := c.FormValues()
		in := manage.RightsInput{Episode: c.FormValue("episode"), Basis: c.FormValue("basis"), Holder: c.FormValue("holder"),
			ContractRef: c.FormValue("contract_ref"), Territories: c.FormValue("territories"), Uses: fv["uses"],
			ValidFrom: c.FormValue("valid_from"), ValidUntil: c.FormValue("valid_until"), State: c.FormValue("state"), Note: c.FormValue("note")}
		ctx, cancel := k.timeout(c)
		defer cancel()
		_, err = ar.CreateRights(ctx, k.actor(c, s), aid, in)
		var bad manage.Invalid
		if errors.As(err, &bad) {
			f := view.AdminRightsForm{Episode: in.Episode, Basis: in.Basis, Holder: in.Holder, ContractRef: in.ContractRef, Territories: in.Territories,
				ValidFrom: in.ValidFrom, ValidUntil: in.ValidUntil, State: in.State, Note: in.Note, Uses: map[string]bool{}}
			for _, u := range in.Uses {
				f.Uses[u] = true
			}
			return show(c, s, aid, http.StatusUnprocessableEntity, f, bad)
		}
		if err != nil {
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/anime/%d/rights", aid), "ok", "rights_created")
	}), k.mw...)
	// Подтверждение — с кодом (ADR 0021: открывает публикацию и просмотр); отклонение — с причиной; отзыв — с причиной и кодом.
	move := func(t manage.RightsTransition) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			rid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			// Куда вернуться при неверном коде: страница прав тайтла из скрытого поля (только число), иначе список тайтлов.
			back := "/admin"
			if v, err := strconv.ParseInt(c.FormValue("anime"), 10, 64); err == nil && v > 0 {
				back = fmt.Sprintf("/admin/anime/%d/rights", v)
			}
			if t == manage.RightsRevoke || t == manage.RightsApprove {
				if ok, err := reauth(c, back); !ok {
					return err
				}
			}
			aid, err := ar.SetRightsState(ctx, k.actor(c, s), rid, t, c.FormValue("reason"))
			if aid > 0 {
				back = fmt.Sprintf("/admin/anime/%d/rights", aid)
			}
			var bad manage.Invalid
			switch {
			case errors.As(err, &bad):
				return redirect(c, back, "e", "rights_reason")
			case errors.Is(err, manage.ErrNoChange):
				return redirect(c, back, "e", "nochange")
			case err != nil:
				return notFound(err)
			}
			return redirect(c, back, "ok", "rights_"+string(t))
		})
	}
	e.POST("/admin/rights/:id/approve", move(manage.RightsApprove), k.mw...)
	e.POST("/admin/rights/:id/reject", move(manage.RightsReject), k.mw...)
	e.POST("/admin/rights/:id/revoke", move(manage.RightsRevoke), k.mw...)
}
