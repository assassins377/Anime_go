package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/feedback"
	"goanime/internal/manage"
	"goanime/web/templates"
	"goanime/web/view"
)

// FeedbackSubmitter — приём обращений (реализует feedback.Service; ADR 0019). Маршруты /feedback
// регистрируются только при включённом флаге feedback (config/flags.yaml; включён по исключению ADR 0033).
type FeedbackSubmitter interface {
	Submit(ctx context.Context, in feedback.Input, viewerID int64, ip string) (string, error)
}

// AdminFeedback — очередь обращений в админке (реализует manage.Service); nil — раздела нет.
type AdminFeedback interface {
	ListFeedback(ctx context.Context, category, state string, before, after int64) ([]db.AdminListFeedbackRow, error)
	Feedback(ctx context.Context, id int64) (db.AdminGetFeedbackRow, error)
	ListFeedbackReplies(ctx context.Context, id int64) ([]db.AdminListFeedbackRepliesRow, error)
	SetFeedbackState(ctx context.Context, a manage.Actor, id int64, state string) error
	SetFeedbackNote(ctx context.Context, a manage.Actor, id int64, note string) error
	ReplyFeedback(ctx context.Context, a manage.Actor, id int64, body string) error
}

var (
	feedbackCategoryLabels = map[string]string{"question": "Вопрос", "suggestion": "Предложение", "bug": "Ошибка", "other": "Другое"}
	feedbackStateLabels    = map[string]string{"new": "новое", "answered": "отвечено", "closed": "закрыто", "spam": "спам"}
)

const (
	feedbackCSRFCookie   = "_csrf_feedback"
	feedbackThrottledMsg = "Слишком много обращений с вашего адреса. Попробуйте через 15 минут."
	feedbackFailMsg      = "Не удалось отправить обращение. Попробуйте позже."
)

func registerFeedback(e *echo.Echo, vf view.Flags, d Deps) {
	fs := d.Feedback
	if !vf.Feedback || fs == nil {
		return
	}
	csrf := middleware.CSRFWithConfig(middleware.CSRFConfig{
		TokenLookup:    "form:_csrf",
		CookieName:     feedbackCSRFCookie,
		CookiePath:     "/feedback",
		CookieHTTPOnly: true,
		CookieSecure:   d.SecureCookies,
		CookieSameSite: http.SameSiteStrictMode,
		CookieMaxAge:   3600,
		ErrorHandler: func(c *echo.Context, err error) error {
			return echo.NewHTTPError(http.StatusForbidden, "")
		},
	})
	mw := []echo.MiddlewareFunc{noStore, sameOrigin(d.BaseURL), csrf}
	feedbackPage := func(c *echo.Context) view.Page {
		return view.Page{Title: lt(c, "page.feedback"), Flags: vf, Description: lt(c, "feedback.lead_short")}
	}
	form := func(c *echo.Context, f view.FeedbackForm) view.FeedbackForm {
		f.CSRF, _ = c.Get(middleware.DefaultCSRFConfig.ContextKey).(string)
		f.Categories = optionList(feedback.Categories, map[string]string{
			"question":   lt(c, "feedback.cat.question"),
			"suggestion": lt(c, "feedback.cat.suggestion"),
			"bug":        lt(c, "feedback.cat.bug"),
			"other":      lt(c, "feedback.cat.other"),
		})
		_, f.SignedIn = viewerSession(c, d)
		return f
	}
	e.GET("/feedback", func(c *echo.Context) error {
		return render(c, http.StatusOK, templates.Feedback(feedbackPage(c), form(c, view.FeedbackForm{Category: "question"})))
	}, mw...)
	e.POST("/feedback", func(c *echo.Context) error {
		in := feedback.Input{Category: c.FormValue("category"), Subject: c.FormValue("subject"), Body: c.FormValue("body"), Email: c.FormValue("email")}
		// Владелец обращения — только из сессии зрителя; из формы не принимается.
		var uid int64
		if s, ok := viewerSession(c, d); ok {
			uid = s.UserID
		}
		ctx, cancel := context.WithTimeout(c.Request().Context(), d.QueryTimeout)
		defer cancel()
		ip := ipKey(c.Request(), d.TrustLoopbackProxy)
		ref, err := fs.Submit(ctx, in, uid, ip)
		f := view.FeedbackForm{Category: in.Category, Subject: in.Subject, Body: in.Body, Email: in.Email}
		var bad feedback.Invalid
		switch {
		case err == nil:
			return render(c, http.StatusOK, templates.Feedback(feedbackPage(c), form(c, view.FeedbackForm{Ref: ref})))
		case errors.As(err, &bad):
			f.Errors = bad
			return render(c, http.StatusUnprocessableEntity, templates.Feedback(feedbackPage(c), form(c, f)))
		case errors.Is(err, feedback.ErrThrottled):
			slog.Warn("feedback throttled", "ip", ip)
			c.Response().Header().Set("Retry-After", "900")
			f.Error = lt(c, "feedback.throttled")
			return render(c, http.StatusTooManyRequests, templates.Feedback(feedbackPage(c), form(c, f)))
		}
		slog.Error("feedback submit", "err", err)
		f.Error = lt(c, "feedback.fail")
		return render(c, http.StatusServiceUnavailable, templates.Feedback(feedbackPage(c), form(c, f)))
	}, mw...)
}

func registerAdminFeedback(e *echo.Echo, k *adminKit, h func(func(*echo.Context, auth.Session) error) echo.HandlerFunc,
	id func(*echo.Context, string) (int64, error), notFound func(error) error, redirect func(*echo.Context, string, string, string) error,
	bar func(*echo.Context, auth.Session, string) view.AdminBar, page func(string) view.Page) {
	af := k.d.AdminFeedback
	if af == nil {
		return
	}
	label := func(m map[string]string, v string) string {
		if l := m[v]; l != "" {
			return l
		}
		return v
	}
	e.GET("/admin/feedback", h(func(c *echo.Context, s auth.Session) error {
		cat, st := c.QueryParam("category"), c.QueryParam("state")
		if _, ok := feedbackCategoryLabels[cat]; !ok {
			cat = ""
		}
		if _, ok := feedbackStateLabels[st]; !ok {
			st = ""
		}
		before, after, err := parseQueueCursor(c.QueryParam("before"), c.QueryParam("after"))
		if err != nil {
			return echo.NewHTTPError(http.StatusBadRequest, "")
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, err := af.ListFeedback(ctx, cat, st, before, after)
		if err != nil {
			return err
		}
		m := view.AdminFeedback{Bar: bar(c, s, "feedback"), Category: cat, State: st,
			Categories: optionList(feedback.Categories, feedbackCategoryLabels), States: optionList(feedback.States, feedbackStateLabels)}
		var firstID, lastID int64
		for i, r := range rows {
			m.Items = append(m.Items, view.AdminFeedbackRow{ID: r.ID, Ref: r.Ref, Subject: r.Subject,
				Category: label(feedbackCategoryLabels, r.Category), State: label(feedbackStateLabels, r.State), Created: fmtTime(r.CreatedAt.Time)})
			if i == 0 {
				firstID = r.ID
			}
			lastID = r.ID
		}
		q := url.Values{}
		if cat != "" {
			q.Set("category", cat)
		}
		if st != "" {
			q.Set("state", st)
		}
		m.Prev, m.Next = queuePager("/admin/feedback", q, len(rows), firstID, lastID, before, after)
		return render(c, http.StatusOK, templates.AdminFeedbackPage(page("Обратная связь"), m))
	}), k.mw...)
	show := func(c *echo.Context, s auth.Session, fid int64, code int, noteInput *string, noteErr, replyBody, replyErr string) error {
		ctx, cancel := k.timeout(c)
		defer cancel()
		r, err := af.Feedback(ctx, fid)
		if err != nil {
			return notFound(err)
		}
		m := view.AdminFeedbackItem{Bar: bar(c, s, "feedback"), Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")],
			ID: r.ID, Ref: r.Ref, Category: label(feedbackCategoryLabels, r.Category), State: label(feedbackStateLabels, r.State), StateCode: r.State,
			Subject: r.Subject, Body: r.Body, Email: r.ReplyEmail.String, Account: r.ViewerEmail.String, Note: r.Note, NoteError: noteErr,
			Created: fmtTime(r.CreatedAt.Time), Updated: fmtTime(r.UpdatedAt.Time),
			RepliesOn: k.vf.FeedbackReplies, ReplyBody: replyBody, ReplyError: replyErr}
		if noteInput != nil {
			m.Note = *noteInput
		}
		if m.RepliesOn {
			if r.ReplyEmail.String == "" {
				m.ReplyOff = adminErrors["feedback_noemail"]
			} else if !k.d.MailOn {
				m.ReplyOff = adminErrors["feedback_mail_off"]
			} else {
				m.CanReply = true
			}
			rows, err := af.ListFeedbackReplies(ctx, fid)
			if err != nil {
				return err
			}
			for _, row := range rows {
				m.Replies = append(m.Replies, view.AdminFeedbackReply{Author: row.Author, Created: fmtTime(row.CreatedAt.Time), Body: row.Body})
			}
		}
		return render(c, code, templates.AdminFeedbackItemPage(page("Обращение "+r.Ref), m))
	}
	e.GET("/admin/feedback/:id", h(func(c *echo.Context, s auth.Session) error {
		fid, err := id(c, "id")
		if err != nil {
			return err
		}
		return show(c, s, fid, http.StatusOK, nil, "", "", "")
	}), k.mw...)
	e.POST("/admin/feedback/:id/state", h(func(c *echo.Context, s auth.Session) error {
		fid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		back := fmt.Sprintf("/admin/feedback/%d", fid)
		err = af.SetFeedbackState(ctx, k.actor(c, s), fid, c.FormValue("state"))
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return echo.NewHTTPError(http.StatusBadRequest, "")
		case errors.Is(err, manage.ErrNoChange):
			return redirect(c, back, "e", "nochange")
		case err != nil:
			return notFound(err)
		}
		return redirect(c, back, "ok", "feedback_state")
	}), k.mw...)
	e.POST("/admin/feedback/:id/note", h(func(c *echo.Context, s auth.Session) error {
		fid, err := id(c, "id")
		if err != nil {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		note := c.FormValue("note")
		err = af.SetFeedbackNote(ctx, k.actor(c, s), fid, note)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return show(c, s, fid, http.StatusUnprocessableEntity, &note, bad["note"], "", "")
		case errors.Is(err, manage.ErrNoChange):
			return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "ok", "nochange")
		case err != nil:
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "ok", "feedback_note")
	}), k.mw...)
	if k.vf.FeedbackReplies {
		e.POST("/admin/feedback/:id/reply", h(func(c *echo.Context, s auth.Session) error {
			fid, err := id(c, "id")
			if err != nil {
				return err
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			body := c.FormValue("body")
			err = af.ReplyFeedback(ctx, k.actor(c, s), fid, body)
			var bad manage.Invalid
			switch {
			case errors.As(err, &bad):
				return show(c, s, fid, http.StatusUnprocessableEntity, nil, "", body, bad["body"])
			case errors.Is(err, manage.ErrReplyNoEmail):
				return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "e", "feedback_noemail")
			case errors.Is(err, manage.ErrReplyThrottled):
				c.Response().Header().Set("Retry-After", "900")
				return show(c, s, fid, http.StatusTooManyRequests, nil, "", body, adminErrors["feedback_throttle"])
			case errors.Is(err, manage.ErrReplyMailOff):
				return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "e", "feedback_mail_off")
			case err != nil:
				if errors.Is(err, manage.ErrNotFound) {
					return notFound(err)
				}
				slog.Error("feedback reply", "err", err, "id", fid)
				return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "e", "feedback_mail")
			}
			return redirect(c, fmt.Sprintf("/admin/feedback/%d", fid), "ok", "feedback_reply")
		}), k.mw...)
	}
}
