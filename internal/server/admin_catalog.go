package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/a-h/templ"
	"github.com/labstack/echo/v5"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/manage"
	"goanime/internal/ratelimit"
	"goanime/internal/viewstats"
	"goanime/web/templates"
	"goanime/web/view"
)

// AdminCatalog — админка каталога и журнал (реализует manage.Service; ADR 0007).
type AdminCatalog interface {
	ListAnime(ctx context.Context, q string, page int) ([]db.AdminListAnimeRow, int, error)
	Anime(ctx context.Context, id int64) (db.AdminGetAnimeRow, []db.AdminListEpisodesRow, error)
	CreateAnime(ctx context.Context, a manage.Actor, in manage.AnimeInput) (int64, error)
	UpdateAnime(ctx context.Context, a manage.Actor, id int64, in manage.AnimeInput) error
	SetAnimePublished(ctx context.Context, a manage.Actor, id int64, publish bool) error
	DeleteAnime(ctx context.Context, a manage.Actor, id int64) error
	Episode(ctx context.Context, id int64) (db.AdminGetEpisodeRow, error)
	CreateEpisode(ctx context.Context, a manage.Actor, animeID int64, in manage.EpisodeInput) (int64, error)
	UpdateEpisode(ctx context.Context, a manage.Actor, id int64, in manage.EpisodeInput) error
	SetEpisodePublished(ctx context.Context, a manage.Actor, id int64, publish bool) error
	DeleteEpisode(ctx context.Context, a manage.Actor, id int64) (int64, error)
	Audit(ctx context.Context, before int64) ([]manage.AuditEntry, error)
	LogAuth(ctx context.Context, a manage.Actor, action string, details map[string]any) error
	// Этап 4 (ADR 0008).
	Terms(ctx context.Context, k manage.TermKind) ([]manage.Term, error)
	CreateTerm(ctx context.Context, a manage.Actor, k manage.TermKind, slug, name, nameEn string) (int64, error)
	RenameTerm(ctx context.Context, a manage.Actor, k manage.TermKind, id int64, name, nameEn string) error
	DeleteTerm(ctx context.Context, a manage.Actor, k manage.TermKind, id int64) error
	AnimeLinks(ctx context.Context, id int64) (manage.Links, error)
	SetTerms(ctx context.Context, a manage.Actor, id int64, genres, studios []int64) error
	AddRelation(ctx context.Context, a manage.Actor, id int64, relatedSlug, kind string) error
	DeleteRelation(ctx context.Context, a manage.Actor, id, relatedID int64) error
	SetFeatured(ctx context.Context, a manage.Actor, id int64, rank int) error
	SetPoster(ctx context.Context, a manage.Actor, id int64, img []byte, size int) (manage.PosterResult, error)
	DeletePoster(ctx context.Context, a manage.Actor, id int64) (string, error)
	PostersEnabled() bool
	// Кадры (ADR 0073).
	ListFrames(ctx context.Context, animeID int64) ([]manage.FrameItem, error)
	AddFrame(ctx context.Context, a manage.Actor, animeID int64, full, thumb []byte, alt string) (manage.FrameItem, error)
	DeleteFrame(ctx context.Context, a manage.Actor, animeID, frameID int64) error
	MoveFrame(ctx context.Context, a manage.Actor, animeID, frameID int64, dir string) error
	FramesEnabled() bool
	FramesPublicOK(ctx context.Context, animeID int64) (bool, error)
}

// adminKit — общие части входа, нужные страницам админки.
type adminKit struct {
	d         Deps
	vf        view.Flags
	a         AdminAuth
	mw        []echo.MiddlewareFunc
	withMFA   func(h func(c *echo.Context, s auth.Session) error) echo.HandlerFunc
	csrf      func(*echo.Context) string
	token     func(*echo.Context) string
	setCookie func(c *echo.Context, v string, maxAge int)
	showLogin func(c *echo.Context, code int, msg, user string) error
	timeout   func(*echo.Context) (context.Context, context.CancelFunc)
}

// bar — меню админки по роли сессии: пункты, на которые у роли нет права, не показываются.
func (k *adminKit) bar(c *echo.Context, s auth.Session, section string) view.AdminBar {
	return view.AdminBar{Username: s.Username, CSRF: k.csrf(c), Section: section, MediaOn: k.d.AdminMedia != nil,
		ViewersOn: k.d.AdminViewers != nil && auth.Can(s.Role, auth.CapViewers), FeedbackOn: k.d.AdminFeedback != nil,
		ArticlesOn: k.d.AdminArticles != nil && k.d.Flags.Enabled("articles") && auth.Can(s.Role, auth.CapArticles),
		PasskeysOn: k.d.Passkeys != nil, StaffOn: k.d.AdminStaff != nil && auth.Can(s.Role, auth.CapStaff),
		RolesOn:          k.d.AdminStaff != nil && k.d.Flags.Enabled("admin_role_management") && auth.Can(s.Role, auth.CapStaff),
		CanApproveRights: auth.Can(s.Role, auth.CapRightsApprove), Moderator: s.Role == auth.RoleModerator,
		ModerationOn:       k.d.Moderation != nil && k.d.Flags.Enabled("moderation") && auth.Can(s.Role, auth.CapModeration),
		EpisodeCommentsOn:  k.d.Moderation != nil && k.d.Flags.Enabled("episode_comments") && auth.Can(s.Role, auth.CapModeration),
		ArticlesCommentsOn: k.d.AdminArticles != nil && k.d.Flags.Enabled("articles") && auth.Can(s.Role, auth.CapModeration),
		ProfilesOn:         profileMod(k.d) != nil && k.d.Flags.Enabled("public_profiles") && auth.Can(s.Role, auth.CapModeration),
		AvatarsOn:          avatarMod(k.d) != nil && k.d.Flags.Enabled("public_profiles") && k.d.Flags.Enabled("avatar_premoderation") && k.d.Avatars != nil && auth.Can(s.Role, auth.CapModeration),
		ViewStatsOn:        k.d.Flags.Enabled("view_stats") && k.d.ViewStats != nil}
}

func (k *adminKit) actor(c *echo.Context, s auth.Session) manage.Actor {
	return manage.Actor{ID: s.UserID, Name: s.Username, IP: ratelimit.ClientIP(c.Request(), k.d.TrustLoopbackProxy)}
}

// logAuth — событие входа в журнал (ошибка журнала не ломает вход, но пишется в лог).
func (k *adminKit) logAuth(c *echo.Context, tok, action string) {
	if k.d.AdminCatalog == nil || tok == "" {
		return
	}
	ctx, cancel := k.timeout(c)
	defer cancel()
	s, err := k.a.Session(ctx, tok)
	if err != nil {
		return
	}
	var det map[string]any
	if s.AuthMethod != "" && s.MFA {
		det = map[string]any{"auth_method": s.AuthMethod}
		// Резервный вход по коду при обязательном ключе (ADR 0027) — отдельное действие в журнале.
		if action == "auth.mfa" && s.AuthMethod == auth.MethodTOTPFallback {
			action = "auth.mfa_fallback"
		}
	}
	if err := k.d.AdminCatalog.LogAuth(ctx, k.actor(c, s), action, det); err != nil {
		slog.Error("admin audit", "action", action, "err", err)
	}
}

// Сообщения после редиректа (?ok=, ?e=) — фиксированный словарь, текст из запроса не выводится.
var adminNotices = map[string]string{
	"created": "Создано.", "saved": "Сохранено.", "published": "Опубликовано.", "unpublished": "Снято с публикации.",
	"deleted": "Удалено.", "ep_created": "Эпизод добавлен.", "nochange": "Изменений нет.",
	"poster": "Постер загружен.", "poster_deleted": "Постер удалён.", "frame": "Кадр загружен.", "frame_deleted": "Кадр удалён.", "frame_moved": "Порядок кадров сохранён.", "featured": "Позиция в подборке сохранена.",
	"terms": "Жанры и студии сохранены.", "related": "Связь добавлена.", "unrelated": "Связь убрана.", "renamed": "Переименовано.",
	"job_retry": "Задача снова в очереди.", "rights_created": "Запись прав добавлена.", "rights_approve": "Права подтверждены.",
	"rights_reject": "Запись отклонена.", "rights_revoke": "Права отозваны: публикация и просмотр закрыты.", "job_cancel": "Задача отменена.",
	"invite_revoked": "Приглашение отозвано.", "feedback_state": "Состояние обращения изменено.", "feedback_note": "Заметка сохранена.", "feedback_reply": "Ответ отправлен.", "viewer_disabled": "Аккаунт заблокирован, сессии завершены.", "viewer_enabled": "Аккаунт разблокирован.", "viewer_sessions": "Сессии зрителя завершены.", "profile_cleared": "Поле профиля очищено.", "avatar_approved": "Аватар одобрен.", "avatar_rejected": "Аватар отклонён, причина показана владельцу.",
	"article_created": "Статья создана.", "article_saved": "Статья сохранена.", "article_published": "Статья опубликована.",
	"article_scheduled": "Публикация запланирована.", "article_archived": "Статья в архиве.", "article_draft": "Статья возвращена в черновик.",
	"article_restored": "Текст восстановлен из правки.", "comment_hidden": "Комментарий скрыт.", "comment_shown": "Комментарий снова виден.",
	"comment_deleted": "Комментарий удалён.",
	"report_resolved": "Жалоба отмечена как разобранная.", "report_rejected": "Жалоба отклонена.",
	"sanction_issued": "Ограничение вынесено.", "sanction_revoked": "Ограничение снято.",
	"appeal_approved": "Апелляция удовлетворена, ограничение снято.", "appeal_rejected": "Апелляция отклонена.",
	"staff_disabled": "Модератор заблокирован, сессии завершены.", "staff_enabled": "Модератор разблокирован.",
	"staff_granted": "Роль администратора назначена, сессии цели завершены.", "staff_revoked": "Роль администратора снята, назначена роль модератора, сессии цели завершены.",
	"staff_granted_nomail": "Роль администратора назначена, сессии цели завершены, но письмо отправить не удалось.", "staff_revoked_nomail": "Роль администратора снята, сессии цели завершены, но письмо отправить не удалось.",
	"passkey_added": "Ключ доступа добавлен.", "passkey_revoked": "Ключ доступа удалён.",
}
var adminErrors = map[string]string{
	"code": codeFailMsg + " Действие не выполнено.", "conflict": "Такой номер эпизода уже есть.", "nochange": "Статус уже такой.",
	"poster_format": "Файл не распознан как изображение JPEG, PNG или WebP.", "poster_big": "Файл или изображение слишком большие (до 5 МБ и 24 Мпикс).",
	"poster_small": "Изображение слишком маленькое (сторона от 200 px).", "poster_busy": "Сейчас обрабатывается другой постер, повторите через минуту.",
	"poster_none": "Выберите файл.", "poster_off": "Загрузка постеров выключена.", "frame_format": "Файл не распознан как изображение JPEG, PNG или WebP.", "frame_big": "Файл или изображение слишком большие (до 5 МБ и 16 Мпикс).",
	"frame_small": "Изображение слишком маленькое (сторона от 200 px).", "frame_busy": "Сейчас обрабатывается другой кадр, повторите через минуту.",
	"frame_none": "Выберите файл.", "frame_off": "Загрузка кадров выключена.", "frame_demo": "Для демо-карточек кадры не добавляются.",
	"avatar_stale": "Заявка уже изменена (владелец заменил файл или её обработал другой сотрудник) либо файл не найден. Обновите список; если заявка осталась, отклоните её.", "avatar_reason": "Укажите причину (от 3 до 300 символов, одной строкой).",
	"frame_full": "У тайтла уже 8 кадров.", "frame_alt": "Подпись длиннее 200 символов или содержит недопустимые знаки.",
	"in_use":         "Нельзя удалить: используется в тайтлах.",
	"featured_taken": "Эта позиция в подборке уже занята другим тайтлом.", "related_dup": "Такая связь уже есть.", "related_self": "Нельзя связать тайтл с самим собой.",
	"job_state":     "Состояние задачи уже изменилось, действие не выполнено.",
	"publish_off":   "Публикация выключена (APP_PUBLICATION=false или bin/admin publication off): опубликовать нельзя, снятие и удаление работают.",
	"norights":      "Нет подтверждённой и действующей записи прав на материал — добавьте её в разделе «Права на материал» тайтла.",
	"rights_reason": "Укажите причину (от 3 до 500 символов).", "job_active": "По этому исходнику уже есть задача в очереди.",
	"feedback_mail":     "Не удалось отправить письмо. Состояние обращения не изменено.",
	"feedback_noemail":  "Ответ по почте недоступен: адрес для ответа не указан.",
	"feedback_throttle": "Слишком много ответов. Попробуйте через 15 минут.",
	"feedback_mail_off": "Отправка писем не настроена.",
	"passkey":           actionPasskeyFailMsg,
	"no_passkey":        actionNoPasskeyMsg,
	"passkey_throttle":  loginThrottledMsg,
	"staff_self":        "Нельзя изменить свою роль.",
	"staff_last_admin":  "Нельзя снять роль с последнего действующего администратора.",
	"staff_disabled":    "Нельзя назначить администратора заблокированной учётке. Сначала разблокируйте её в разделе «Персонал».",
	"staff_email":       "Укажите адрес электронной почты, чтобы уведомить сотрудника.",
	"staff_mail_off":    "Отправка писем не настроена, роль не изменена.",
	"staff_nochange":    "У этой учётки уже такая роль.",
}

const reauthThrottledMsg = "Слишком много неверных кодов. Войдите заново."

func optionList(vals []string, labels map[string]string) []view.Option {
	out := make([]view.Option, len(vals))
	for i, v := range vals {
		l := labels[v]
		if l == "" {
			l = v
		}
		out[i] = view.Option{Value: v, Label: l}
	}
	return out
}

var relationLabels = map[string]string{"sequel": "Сиквел", "prequel": "Приквел", "side_story": "Побочная история", "spin_off": "Спин-офф",
	"movie": "Фильм", "alternative": "Альтернативная версия", "other": "Другое"}

var (
	kindLabels    = map[string]string{"tv": "TV-сериал", "movie": "Фильм", "ova": "OVA", "ona": "ONA"}
	releaseLabels = map[string]string{"announced": "Анонс", "ongoing": "Выходит", "completed": "Завершён", "paused": "Приостановлен", "cancelled": "Отменён"}
)

func fmtTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") }

func registerAdminCatalog(e *echo.Echo, k *adminKit) {
	mc := k.d.AdminCatalog
	page := func(title string) view.Page { return view.Page{Title: title, Flags: k.vf} }
	bar := k.bar
	h := func(f func(c *echo.Context, s auth.Session) error) echo.HandlerFunc {
		return k.withMFA(func(c *echo.Context, s auth.Session) error {
			if mc == nil {
				return echo.NewHTTPError(http.StatusServiceUnavailable, "")
			}
			return f(c, s)
		})
	}
	id := func(c *echo.Context, name string) (int64, error) {
		v, err := strconv.ParseInt(c.Param(name), 10, 64)
		if err != nil || v < 1 || strconv.FormatInt(v, 10) != c.Param(name) {
			return 0, echo.NewHTTPError(http.StatusNotFound, "")
		}
		return v, nil
	}
	notFound := func(err error) error {
		if errors.Is(err, manage.ErrNotFound) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		return err
	}
	redirect := func(c *echo.Context, path, key, val string) error {
		return c.Redirect(http.StatusSeeOther, path+sep(path)+url.Values{key: {val}}.Encode())
	}
	// reauth — повторная проверка кода; false — ответ уже отправлен.
	reauth := func(c *echo.Context, back string) (bool, error) {
		ctx, cancel := k.timeout(c)
		defer cancel()
		err := k.a.Reauth(ctx, k.token(c), c.FormValue("code"))
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, auth.ErrInvalid):
			slog.Warn("admin reauth failed", "ip", ipKey(c.Request(), k.d.TrustLoopbackProxy))
			return false, redirect(c, back, "e", "code")
		case errors.Is(err, auth.ErrThrottled):
			k.setCookie(c, "", -1)
			slog.Warn("admin reauth throttled", "ip", ipKey(c.Request(), k.d.TrustLoopbackProxy))
			c.Response().Header().Set("Retry-After", "900")
			return false, k.showLogin(c, http.StatusTooManyRequests, reauthThrottledMsg, "")
		case errors.Is(err, auth.ErrNoSession), errors.Is(err, auth.ErrMFAState):
			k.setCookie(c, "", -1)
			return false, c.Redirect(http.StatusSeeOther, "/login")
		}
		return false, err
	}
	// confirmDelete — удаление тайтла/эпизода: модератор при флаге — только ключ (ADR 0069), иначе повторный код.
	confirmDelete := func(c *echo.Context, s auth.Session, action, targetType string, targetID int64, back string) (bool, error) {
		if !k.deletePasskey(s) {
			return reauth(c, back)
		}
		return k.confirmPasskeyOnly(c, action, targetType, targetID, map[string]any{}, func(code int, key string) error {
			if code == http.StatusTooManyRequests {
				c.Response().Header().Set("Retry-After", "900")
			}
			return redirect(c, back, "e", key)
		})
	}
	animeForm := func(c *echo.Context, s auth.Session, f view.AdminAnimeForm) view.AdminAnimeForm {
		f.Bar = bar(c, s, "anime")
		f.DeletePasskey = k.deletePasskey(s)
		f.Kinds = optionList(manage.Kinds, kindLabels)
		f.Ratings = optionList(manage.AgeRatings, nil)
		f.Releases = optionList(manage.ReleaseStatuses, releaseLabels)
		f.Notice = adminNotices[c.QueryParam("ok")]
		if f.Error == "" {
			f.Error = adminErrors[c.QueryParam("e")]
		}
		return f
	}
	// loadAnime — карточка тайтла из БД (поля формы — текущие значения).
	loadAnime := func(c *echo.Context, aid int64) (view.AdminAnimeForm, error) {
		ctx, cancel := k.timeout(c)
		defer cancel()
		a, eps, err := mc.Anime(ctx, aid)
		if err != nil {
			return view.AdminAnimeForm{}, notFound(err)
		}
		f := view.AdminAnimeForm{ID: a.ID, Slug: a.Slug, Title: a.Title, TitleEn: a.TitleEn, AltTitles: a.AltTitles, Synopsis: a.Synopsis, SynopsisEn: a.SynopsisEn, Kind: string(a.Kind), Year: strconv.Itoa(int(a.Year)),
			AgeRating: a.AgeRating, Release: string(a.ReleaseStatus), Published: a.Status == db.ContentStatusPublished, PublicURL: "/anime/" + a.Slug, NewNumber: "1"}
		maxN := 0
		for _, e := range eps {
			f.Episodes = append(f.Episodes, view.AdminEpisodeRow{ID: e.ID, Number: int(e.Number), Title: e.Title, Published: e.Status == db.ContentStatusPublished})
			maxN = max(maxN, int(e.Number))
		}
		f.NewNumber = strconv.Itoa(maxN + 1)
		// Этап 4: постер, подборка, жанры/студии, связи.
		f.PostersEnabled, f.PosterMax = mc.PostersEnabled(), "5 МБ"
		if a.PosterKey.Valid {
			f.PosterURL = "/media/posters/" + a.PosterKey.String + ".webp"
		}
		if k.d.Flags.Enabled("title_frames") && mc.FramesEnabled() && f.ID != 0 {
			f.FramesOn, f.FrameMax, f.FramesDemo = true, "5 МБ", view.IsDemoSlug(a.Slug)
			if items, err := mc.ListFrames(ctx, aid); err == nil {
				for _, it := range items {
					f.Frames = append(f.Frames, view.AdminFrame{ID: it.ID, Position: it.Position, URL: it.URL, ThumbURL: it.ThumbURL, Alt: it.Alt})
				}
			}
			if ok, err := mc.FramesPublicOK(ctx, aid); err == nil {
				f.FramesPub = ok
			}
		}
		if a.FeaturedRank.Valid {
			f.Featured = strconv.Itoa(int(a.FeaturedRank.Int16))
		}
		f.FeaturedRetired = k.d.Flags.Enabled("trending_auto")
		links, err := mc.AnimeLinks(ctx, aid)
		if err != nil {
			return f, err
		}
		for kind, dst := range map[manage.TermKind]*[]view.Check{manage.Genre: &f.Genres, manage.Studio: &f.Studios} {
			terms, err := mc.Terms(ctx, kind)
			if err != nil {
				return f, err
			}
			sel := links.Genres
			if kind == manage.Studio {
				sel = links.Studios
			}
			for _, t := range terms {
				*dst = append(*dst, view.Check{ID: t.ID, Name: t.Name, Checked: slices.Contains(sel, t.ID)})
			}
		}
		for _, r := range links.Relations {
			f.Relations = append(f.Relations, view.AdminRelation{RelatedID: r.RelatedID, Title: r.Title, Kind: relationLabels[string(r.Kind)], Published: r.Status == db.ContentStatusPublished})
		}
		f.RelKinds = optionList(manage.RelationKinds, relationLabels)
		return f, nil
	}
	input := func(c *echo.Context) manage.AnimeInput {
		return manage.AnimeInput{Slug: c.FormValue("slug"), Title: c.FormValue("title"), TitleEn: c.FormValue("title_en"), AltTitles: c.FormValue("alt_titles"), Synopsis: c.FormValue("synopsis"), SynopsisEn: c.FormValue("synopsis_en"),
			Kind: c.FormValue("kind"), Year: c.FormValue("year"), AgeRating: c.FormValue("age_rating"), ReleaseStatus: c.FormValue("release_status")}
	}
	withInput := func(f view.AdminAnimeForm, in manage.AnimeInput) view.AdminAnimeForm {
		f.Title, f.TitleEn, f.AltTitles, f.Synopsis, f.SynopsisEn, f.Kind, f.Year, f.AgeRating, f.Release = in.Title, in.TitleEn, in.AltTitles, in.Synopsis, in.SynopsisEn, in.Kind, in.Year, in.AgeRating, in.ReleaseStatus
		if f.ID == 0 {
			f.Slug = in.Slug
		}
		return f
	}
	render422 := func(c *echo.Context, title string, comp templ.Component) error {
		return render(c, http.StatusUnprocessableEntity, comp)
	}

	e.GET("/admin", h(func(c *echo.Context, s auth.Session) error {
		q := c.QueryParam("q")
		pg, _ := strconv.Atoi(c.QueryParam("page"))
		if pg < 1 {
			pg = 1
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, total, err := mc.ListAnime(ctx, q, pg)
		if err != nil {
			return err
		}
		l := view.AdminAnimeList{Bar: bar(c, s, "anime"), Notice: adminNotices[c.QueryParam("ok")], Query: q, Total: total, Page: pg}
		for _, r := range rows {
			l.Items = append(l.Items, view.AdminAnimeRow{ID: r.ID, Title: r.Title, Slug: r.Slug, Kind: kindLabels[string(r.Kind)], Year: int(r.Year),
				Published: r.Status == db.ContentStatusPublished, Episodes: int(r.Episodes), Updated: fmtTime(r.UpdatedAt.Time)})
		}
		link := func(p int) string {
			v := url.Values{"page": {strconv.Itoa(p)}}
			if q != "" {
				v.Set("q", q)
			}
			return "/admin?" + v.Encode()
		}
		if pg > 1 {
			l.Prev = link(pg - 1)
		}
		if pg*manage.PageSize < total {
			l.Next = link(pg + 1)
		}
		return render(c, http.StatusOK, templates.AdminAnimeList(page("Тайтлы"), l))
	}), k.mw...)

	e.GET("/admin/anime/new", h(func(c *echo.Context, s auth.Session) error {
		f := animeForm(c, s, view.AdminAnimeForm{Kind: "tv", AgeRating: "18+", Release: "completed", Year: strconv.Itoa(time.Now().Year())})
		return render(c, http.StatusOK, templates.AdminAnimeForm(page("Новый тайтл"), f))
	}), k.mw...)

	e.POST("/admin/anime", h(func(c *echo.Context, s auth.Session) error {
		in := input(c)
		ctx, cancel := k.timeout(c)
		defer cancel()
		nid, err := mc.CreateAnime(ctx, k.actor(c, s), in)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad):
			return render422(c, "", templates.AdminAnimeForm(page("Новый тайтл"), withInput(animeForm(c, s, view.AdminAnimeForm{Errors: bad}), in)))
		case errors.Is(err, manage.ErrConflict):
			f := withInput(animeForm(c, s, view.AdminAnimeForm{Errors: map[string]string{"slug": "Такой слаг уже есть."}}), in)
			return render(c, http.StatusConflict, templates.AdminAnimeForm(page("Новый тайтл"), f))
		case err != nil:
			return err
		}
		return redirect(c, fmt.Sprintf("/admin/anime/%d", nid), "ok", "created")
	}), k.mw...)

	e.GET("/admin/anime/:id", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		f, err := loadAnime(c, aid)
		if err != nil {
			return err
		}
		if k.d.Flags.Enabled("view_stats") && k.d.ViewStats != nil {
			days, err := viewstats.ParsePeriod(c.QueryParam("days"))
			if err != nil {
				return echo.NewHTTPError(http.StatusBadRequest, "")
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			ser, err := k.d.ViewStats.Anime(ctx, aid, days)
			if err != nil {
				return err
			}
			v := adminViews(ser, fmt.Sprintf("/admin/anime/%d/stats.csv?days=%d", aid, days), fmt.Sprintf("/admin/anime/%d", aid))
			v.Caption = "Просмотры"
			f.Views = &v
		}
		return render(c, http.StatusOK, templates.AdminAnimeForm(page(f.Title), animeForm(c, s, f)))
	}), k.mw...)

	e.POST("/admin/anime/:id", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		in := input(c)
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.UpdateAnime(ctx, k.actor(c, s), aid, in)
		var bad manage.Invalid
		if errors.As(err, &bad) {
			f, lerr := loadAnime(c, aid)
			if lerr != nil {
				return lerr
			}
			f = withInput(f, in)
			f.Errors = bad
			return render422(c, "", templates.AdminAnimeForm(page(f.Slug), animeForm(c, s, f)))
		}
		if err != nil {
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/anime/%d", aid), "ok", "saved")
	}), k.mw...)

	// Публикация: без повторного кода; снятие и удаление — с кодом (L2: минимум удаление и снятие).
	setAnime := func(publish bool) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			aid, err := id(c, "id")
			if err != nil {
				return err
			}
			back := fmt.Sprintf("/admin/anime/%d", aid)
			if !publish {
				if ok, err := reauth(c, back); !ok {
					return err
				}
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = mc.SetAnimePublished(ctx, k.actor(c, s), aid, publish)
			if errors.Is(err, manage.ErrPublishOff) {
				return redirect(c, back, "e", "publish_off")
			}
			if errors.Is(err, manage.ErrNoChange) {
				return redirect(c, back, "e", "nochange")
			}
			if err != nil {
				return notFound(err)
			}
			return redirect(c, back, "ok", map[bool]string{true: "published", false: "unpublished"}[publish])
		})
	}
	e.POST("/admin/anime/:id/publish", setAnime(true), k.mw...)
	e.POST("/admin/anime/:id/unpublish", setAnime(false), k.mw...)

	e.POST("/admin/anime/:id/delete", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		if ok, err := confirmDelete(c, s, auth.ActionAnimeDelete, auth.TargetAnime, aid, fmt.Sprintf("/admin/anime/%d", aid)); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		if err := mc.DeleteAnime(ctx, k.actor(c, s), aid); err != nil {
			return notFound(err)
		}
		return redirect(c, "/admin", "ok", "deleted")
	}), k.mw...)

	e.POST("/admin/anime/:id/episodes", h(func(c *echo.Context, s auth.Session) error {
		aid, err := id(c, "id")
		if err != nil {
			return err
		}
		in := manage.EpisodeInput{Number: c.FormValue("number"), Title: c.FormValue("title"), TitleEn: c.FormValue("title_en")}
		ctx, cancel := k.timeout(c)
		defer cancel()
		_, err = mc.CreateEpisode(ctx, k.actor(c, s), aid, in)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad), errors.Is(err, manage.ErrConflict):
			f, lerr := loadAnime(c, aid)
			if lerr != nil {
				return lerr
			}
			f.NewNumber, f.EpTitle, f.EpTitleEn, f.EpErrors = in.Number, in.Title, in.TitleEn, bad
			code := http.StatusUnprocessableEntity
			if bad == nil {
				f.EpErrors, code = map[string]string{"number": adminErrors["conflict"]}, http.StatusConflict
			}
			return render(c, code, templates.AdminAnimeForm(page(f.Title), animeForm(c, s, f)))
		case err != nil:
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/anime/%d", aid), "ok", "ep_created")
	}), k.mw...)

	episodeForm := func(c *echo.Context, s auth.Session, e db.AdminGetEpisodeRow) view.AdminEpisodeForm {
		f := view.AdminEpisodeForm{Bar: bar(c, s, "anime"), Notice: adminNotices[c.QueryParam("ok")], Error: adminErrors[c.QueryParam("e")],
			ID: e.ID, AnimeID: e.AnimeID, AnimeTitle: e.AnimeTitle, Number: strconv.Itoa(int(e.Number)), Title: e.Title, TitleEn: e.TitleEn, Published: e.Status == db.ContentStatusPublished}
		f.DeletePasskey = k.deletePasskey(s)
		if am := k.d.AdminMedia; am != nil {
			ctx, cancel := k.timeout(c)
			defer cancel()
			f.MediaOn, f.Source = true, loadSource(ctx, am, e.ID)
		}
		return f
	}
	loadEpisode := func(c *echo.Context) (db.AdminGetEpisodeRow, error) {
		eid, err := id(c, "id")
		if err != nil {
			return db.AdminGetEpisodeRow{}, err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		ep, err := mc.Episode(ctx, eid)
		return ep, notFound(err)
	}
	e.GET("/admin/episodes/:id", h(func(c *echo.Context, s auth.Session) error {
		ep, err := loadEpisode(c)
		if err != nil {
			return err
		}
		return render(c, http.StatusOK, templates.AdminEpisodeForm(page("Эпизод"), episodeForm(c, s, ep)))
	}), k.mw...)
	e.POST("/admin/episodes/:id", h(func(c *echo.Context, s auth.Session) error {
		ep, err := loadEpisode(c)
		if err != nil {
			return err
		}
		in := manage.EpisodeInput{Number: c.FormValue("number"), Title: c.FormValue("title"), TitleEn: c.FormValue("title_en")}
		ctx, cancel := k.timeout(c)
		defer cancel()
		err = mc.UpdateEpisode(ctx, k.actor(c, s), ep.ID, in)
		var bad manage.Invalid
		switch {
		case errors.As(err, &bad), errors.Is(err, manage.ErrConflict):
			f := episodeForm(c, s, ep)
			f.Number, f.Title, f.Errors = in.Number, in.Title, bad
			code := http.StatusUnprocessableEntity
			if bad == nil {
				f.Errors, code = map[string]string{"number": adminErrors["conflict"]}, http.StatusConflict
			}
			return render(c, code, templates.AdminEpisodeForm(page("Эпизод"), f))
		case err != nil:
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/episodes/%d", ep.ID), "ok", "saved")
	}), k.mw...)
	setEpisode := func(publish bool) echo.HandlerFunc {
		return h(func(c *echo.Context, s auth.Session) error {
			eid, err := id(c, "id")
			if err != nil {
				return err
			}
			back := fmt.Sprintf("/admin/episodes/%d", eid)
			if !publish {
				if ok, err := reauth(c, back); !ok {
					return err
				}
			}
			ctx, cancel := k.timeout(c)
			defer cancel()
			err = mc.SetEpisodePublished(ctx, k.actor(c, s), eid, publish)
			if errors.Is(err, manage.ErrPublishOff) {
				return redirect(c, back, "e", "publish_off")
			}
			if errors.Is(err, manage.ErrNoChange) {
				return redirect(c, back, "e", "nochange")
			}
			if errors.Is(err, manage.ErrNoRights) {
				return redirect(c, back, "e", "norights")
			}
			if err != nil {
				return notFound(err)
			}
			return redirect(c, back, "ok", map[bool]string{true: "published", false: "unpublished"}[publish])
		})
	}
	e.POST("/admin/episodes/:id/publish", setEpisode(true), k.mw...)
	e.POST("/admin/episodes/:id/unpublish", setEpisode(false), k.mw...)
	e.POST("/admin/episodes/:id/delete", h(func(c *echo.Context, s auth.Session) error {
		eid, err := id(c, "id")
		if err != nil {
			return err
		}
		if ok, err := confirmDelete(c, s, auth.ActionEpisodeDelete, auth.TargetEpisode, eid, fmt.Sprintf("/admin/episodes/%d", eid)); !ok {
			return err
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		aid, err := mc.DeleteEpisode(ctx, k.actor(c, s), eid)
		if err != nil {
			return notFound(err)
		}
		return redirect(c, fmt.Sprintf("/admin/anime/%d", aid), "ok", "deleted")
	}), k.mw...)

	e.GET("/admin/audit", h(func(c *echo.Context, s auth.Session) error {
		before, _ := strconv.ParseInt(c.QueryParam("before"), 10, 64)
		if before < 0 {
			before = 0
		}
		ctx, cancel := k.timeout(c)
		defer cancel()
		rows, err := mc.Audit(ctx, before)
		if err != nil {
			return err
		}
		a := view.AdminAudit{Bar: bar(c, s, "audit")}
		for _, r := range rows {
			it := view.AdminAuditRow{At: fmtTime(r.At.Time), Actor: r.Actor, Action: r.Action, IP: r.Ip, Details: r.Details, Object: r.ObjectType}
			if r.ObjectID.Valid {
				it.Object = fmt.Sprintf("%s #%d", r.ObjectType, r.ObjectID.Int64)
				switch r.ObjectType {
				case "anime":
					it.Link = fmt.Sprintf("/admin/anime/%d", r.ObjectID.Int64)
				case "episode":
					it.Link = fmt.Sprintf("/admin/episodes/%d", r.ObjectID.Int64)
				case "media_job":
					if k.d.AdminMedia != nil {
						it.Link = "/admin/media"
					}
				}
			}
			a.Items = append(a.Items, it)
		}
		if len(rows) == manage.PageSize {
			a.Next = fmt.Sprintf("/admin/audit?before=%d", rows[len(rows)-1].ID)
		}
		return render(c, http.StatusOK, templates.AdminAudit(page("Журнал действий"), a))
	}), k.mw...)
	registerAdminStage4(e, k, h, id, notFound, redirect, reauth, loadAnime, animeForm, bar, page)
	registerAdminFrames(e, k, h, id, notFound, redirect, confirmDelete)
	registerAdminMedia(e, k, h, id, notFound, redirect, bar, page)
	registerAdminRights(e, k, h, id, notFound, redirect, reauth, bar, page)
	registerAdminViewers(e, k, h, id, redirect, bar, page, reauth)
	registerAdminAvatars(e, k, h, id, redirect, bar, page)
	registerAdminFeedback(e, k, h, id, notFound, redirect, bar, page)
	registerAdminArticles(e, k, h, id, notFound, redirect, bar, page)
	registerAdminStaff(e, k, h, reauth, bar, page)
	registerAdminModeration(e, k, h, id, notFound, redirect, reauth, bar, page)
}
