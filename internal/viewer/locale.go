package viewer

import (
	"context"

	"goanime/internal/db"
	"goanime/internal/i18n"
	"goanime/internal/mail"
)

// SetLocale запоминает предпочитаемый язык писем (ru|en). Ошибка БД не должна ломать /lang.
func (s Service) SetLocale(ctx context.Context, userID int64, lang string) error {
	if userID <= 0 || s.DB == nil {
		return nil
	}
	_, err := db.New(s.DB).SetViewerLocaleByID(ctx, db.SetViewerLocaleByIDParams{
		ID: userID, Locale: string(i18n.Parse(lang)),
	})
	return err
}

func rememberLocale(ctx context.Context, q *db.Queries, userID int64) {
	lang, ok := i18n.ExplicitFrom(ctx)
	if !ok || userID <= 0 || q == nil {
		return
	}
	_, _ = q.SetViewerLocaleByID(ctx, db.SetViewerLocaleByIDParams{ID: userID, Locale: string(lang)})
}

// mailCtx — язык письма: locale в профиле, иначе cookie запроса, иначе русский.
// При выключенном i18n_en_content письма остаются русскими.
func (s Service) mailCtx(ctx context.Context, email string, userID int64) context.Context {
	if !i18n.ContentFrom(ctx) {
		return i18n.With(ctx, i18n.RU, i18n.ReturnPath(ctx))
	}
	lang := i18n.LangFrom(ctx)
	if s.DB != nil {
		q := db.New(s.DB)
		var loc string
		var err error
		if userID > 0 {
			loc, err = q.GetViewerLocaleByID(ctx, userID)
		} else if email != "" {
			loc, err = q.GetViewerLocaleByEmail(ctx, email)
		}
		if err == nil && loc != "" {
			lang = i18n.Parse(loc)
		}
	}
	return i18n.With(i18n.WithContent(ctx, true), lang, i18n.ReturnPath(ctx))
}

func mailMsg(ctx context.Context, to, subjectKey, bodyKey string, args ...any) mail.Message {
	return mail.Message{To: to, Subject: i18n.T(ctx, subjectKey), Text: i18n.T(ctx, bodyKey, args...)}
}
