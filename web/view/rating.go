package view

import (
	"context"
	"goanime/internal/i18n"
)

// Оценки тайтлов (L4, флаг ratings; ADR 0031).

// RatingMax — верх шкалы (rating.Max; CHECK в миграции 00027). RatingMinTop — минимум оценок
// для «Топ по оценкам» (rating.MinTop; подпись блока на главной).
const (
	RatingMax    = 5
	RatingMinTop = 10
)

// TopRatedSub — подпись блока «Топ по оценкам».
func TopRatedSub(ctx context.Context) string {
	return i18n.T(ctx, "home.top_sub", RatingMinTop)
}

// RatingSummary — средняя и число оценок. Score пусто — оценок меньше порога показа.
type RatingSummary struct {
	Votes int
	Score string
}

// VotesText — «128 оценок», «1 оценка», «3 оценки».
func VotesText(ctx context.Context, n int) string {
	if i18n.LangFrom(ctx) == i18n.EN {
		if n == 1 {
			return i18n.T(ctx, "rating.votes_1", n)
		}
		return i18n.T(ctx, "rating.votes", n)
	}
	switch n10, n100 := n%10, n%100; {
	case n10 == 1 && n100 != 11:
		return i18n.T(ctx, "rating.votes_1", n)
	case n10 >= 2 && n10 <= 4 && (n100 < 12 || n100 > 14):
		return i18n.T(ctx, "rating.votes_2", n)
	}
	return i18n.T(ctx, "rating.votes", n)
}

// Text — строка сводки: «4.3», «Оценок пока мало», «Нет оценок».
func (r RatingSummary) Text(ctx context.Context) string {
	switch {
	case r.Score != "":
		return r.Score
	case r.Votes > 0:
		return i18n.T(ctx, "rating.few")
	default:
		return i18n.T(ctx, "rating.none")
	}
}

// Label — доступное имя: «Оценка 4.3 из 5, 128 оценок».
func (r RatingSummary) Label(ctx context.Context) string {
	if r.Score == "" {
		return r.Text(ctx)
	}
	return i18n.T(ctx, "rating.label", r.Score, RatingMax, VotesText(ctx, r.Votes))
}

// RatingState — что зритель может сделать с оценкой.
type RatingState int

const (
	RatingGuest       RatingState = iota // не вошёл: средняя и приглашение войти
	RatingUnconfirmed                    // адрес не подтверждён: оценивать нельзя
	RatingUnavailable                    // тайтл сейчас недоступен для просмотра (права, страна)
	RatingCan                            // форма оценки
)

// RatingBlock — блок «Оценка» на странице тайтла.
type RatingBlock struct {
	On      bool
	Summary RatingSummary
	State   RatingState
	Mine    int    // своя оценка 1–5; 0 — не ставил
	CSRF    string // токен формы (только RatingCan)
	Action  string // POST /account/ratings/<slug>
	Login   string // ссылка на вход с возвратом (гость; пусто — аккаунтов нет)
}

// RatingOption — кнопка шкалы.
type RatingOption struct {
	Value int
	On    bool // не больше своей оценки — звезда закрашена
	Mine  bool // ровно своя оценка (aria-pressed)
}

// Options — кнопки 1…RatingMax.
func (b RatingBlock) Options() []RatingOption {
	out := make([]RatingOption, 0, RatingMax)
	for v := 1; v <= RatingMax; v++ {
		out = append(out, RatingOption{Value: v, On: b.Mine > 0 && v <= b.Mine, Mine: v == b.Mine})
	}
	return out
}

// OptionLabel — доступное имя кнопки: «Поставить 4 из 5».
func (o RatingOption) OptionLabel(ctx context.Context) string {
	return i18n.T(ctx, "rating.set", o.Value, RatingMax)
}
