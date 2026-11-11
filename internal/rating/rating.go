// Package rating — оценки тайтлов зрителями (L4, флаг ratings; ADR 0031): шкала, пороги показа
// и подстановка средней в карточки. Запись оценок — viewer.Service (владелец только из сессии).
package rating

import (
	"context"
	"fmt"
	"strconv"

	"goanime/internal/db"
	"goanime/web/view"
)

const (
	// Min, Max — шкала оценки (матрица 1.3: «9.1, 8.8»; макет preview/title.html — кнопки 1–10).
	Min = 1
	Max = view.RatingMax
	// MinShown — с какого числа оценок показывать среднюю. При одной-двух оценках средняя
	// раскрывает оценку конкретного зрителя, поэтому показывается только «оценок пока мало».
	MinShown = 3
	// MinTop — минимум оценок для блока «Топ по оценкам» (макет: «минимум 10 оценок»).
	MinTop = view.RatingMinTop
	// TopLimit — карточек в блоке «Топ по оценкам» (как «Новые в каталоге»).
	TopLimit = 14
)

// Summary — средняя и число оценок тайтла.
type Summary struct {
	Votes int
	Avg   float64
}

// Shown — средняя показывается (оценок не меньше MinShown).
func (s Summary) Shown() bool { return s.Votes >= MinShown }

// Score — средняя с одной цифрой после точки («8.6»), как в макете; "" — не показывать.
func (s Summary) Score() string {
	if !s.Shown() {
		return ""
	}
	return strconv.FormatFloat(s.Avg, 'f', 1, 64)
}

// View — сводка для страницы тайтла.
func (s Summary) View() view.RatingSummary {
	return view.RatingSummary{Votes: s.Votes, Score: s.Score()}
}

// Summaries — средние по id тайтлов одним запросом; тайтлов без оценок в ответе нет.
func Summaries(ctx context.Context, q *db.Queries, ids []int64) (map[int64]Summary, error) {
	out := map[int64]Summary{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListAnimeRatingSummaries(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("ratings: %w", err)
	}
	for _, r := range rows {
		out[r.AnimeID] = Summary{Votes: int(r.Votes), Avg: r.AvgScore}
	}
	return out, nil
}

// Fill подставляет «★ 8.6 (128)» в карточки с ID (только при достаточном числе оценок).
// Карточки из нескольких списков проходят одним запросом.
func Fill(ctx context.Context, q *db.Queries, lists ...[]view.Card) error {
	var ids []int64
	seen := map[int64]bool{}
	for _, l := range lists {
		for _, c := range l {
			if c.ID > 0 && !seen[c.ID] {
				seen[c.ID] = true
				ids = append(ids, c.ID)
			}
		}
	}
	m, err := Summaries(ctx, q, ids)
	if err != nil {
		return err
	}
	for _, l := range lists {
		for i := range l {
			if s, ok := m[l[i].ID]; ok && s.Shown() {
				l[i].Score, l[i].Votes = s.Score(), s.Votes
			}
		}
	}
	return nil
}
