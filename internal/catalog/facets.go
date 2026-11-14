package catalog

import (
	"context"
	"sync"
	"time"

	"goanime/internal/db"
)

// Facets — данные для фильтров каталога (жанры и годы со счётчиками опубликованного).
type Facets struct {
	Genres  []db.ListGenresWithCountsRow
	Years   []db.ListYearsWithCountsRow
	Studios []db.ListStudiosWithCountsRow
}

// FacetCache держит Facets не дольше TTL: фильтры одинаковы для всех запросов,
// поэтому поток запросов каталога не пересчитывает агрегаты каждый раз.
// Ошибки не кэшируются. Нулевой TTL — без кэша.
type FacetCache struct {
	TTL time.Duration
	Now func() time.Time // для тестов; nil — time.Now

	mu      sync.Mutex
	val     Facets
	expires time.Time
	ok      bool
}

// Get возвращает кэшированное значение или вызывает load.
func (c *FacetCache) Get(ctx context.Context, load func(context.Context) (Facets, error)) (Facets, error) {
	if c == nil || c.TTL <= 0 {
		return load(ctx)
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	c.mu.Lock()
	defer c.mu.Unlock() // один загрузчик за раз: при промахе остальные ждут, а не бьют БД параллельно
	if c.ok && now().Before(c.expires) {
		return c.val, nil
	}
	v, err := load(ctx)
	if err != nil {
		return v, err
	}
	c.val, c.expires, c.ok = v, now().Add(c.TTL), true
	return v, nil
}
