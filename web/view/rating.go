package view

import (
	"fmt"
	"strconv"
)

// Оценки тайтлов (L4, флаг ratings; ADR 0031).

// RatingMax — верх шкалы (rating.Max; CHECK в миграции 00027). RatingMinTop — минимум оценок
// для «Топ по оценкам» (rating.MinTop; подпись блока на главной).
const (
	RatingMax    = 10
	RatingMinTop = 10
)

// TopRatedSub — подпись блока «Топ по оценкам».
func TopRatedSub() string {
	return fmt.Sprintf("Лучшие тайтлы по мнению зрителей, минимум %d оценок.", RatingMinTop)
}

// RatingSummary — средняя и число оценок. Score пусто — оценок меньше порога показа.
type RatingSummary struct {
	Votes int
	Score string
}

// VotesText — «128 оценок», «1 оценка», «3 оценки».
func VotesText(n int) string {
	w := "оценок"
	switch n10, n100 := n%10, n%100; {
	case n10 == 1 && n100 != 11:
		w = "оценка"
	case n10 >= 2 && n10 <= 4 && (n100 < 12 || n100 > 14):
		w = "оценки"
	}
	return strconv.Itoa(n) + " " + w
}

// Text — строка сводки: «8.6», «Оценок пока мало», «Нет оценок».
func (r RatingSummary) Text() string {
	switch {
	case r.Score != "":
		return r.Score
	case r.Votes > 0:
		return "Оценок пока мало"
	default:
		return "Нет оценок"
	}
}

// Label — доступное имя: «Оценка 8.6 из 10, 128 оценок».
func (r RatingSummary) Label() string {
	if r.Score == "" {
		return r.Text()
	}
	return fmt.Sprintf("Оценка %s из %d, %s", r.Score, RatingMax, VotesText(r.Votes))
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
	Mine    int    // своя оценка 1–10; 0 — не ставил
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

// OptionLabel — доступное имя кнопки: «Поставить 7 из 10».
func (o RatingOption) OptionLabel() string {
	return fmt.Sprintf("Поставить %d из %d", o.Value, RatingMax)
}
