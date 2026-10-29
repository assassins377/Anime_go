package catalog

import (
	"context"
	"errors"
	"testing"
	"time"

	"goanime/internal/db"
)

func TestFacetCache(t *testing.T) {
	now := time.Unix(1000, 0)
	c := &FacetCache{TTL: time.Minute, Now: func() time.Time { return now }}
	calls := 0
	load := func(context.Context) (Facets, error) {
		calls++
		return Facets{Years: []db.ListYearsWithCountsRow{{Year: int16(calls)}}}, nil
	}
	ctx := context.Background()
	for range 3 {
		if f, _ := c.Get(ctx, load); f.Years[0].Year != 1 {
			t.Fatal("ожидалось значение из кэша")
		}
	}
	now = now.Add(61 * time.Second)
	if f, _ := c.Get(ctx, load); f.Years[0].Year != 2 || calls != 2 {
		t.Fatalf("после TTL ожидалась перезагрузка, calls=%d", calls)
	}
	// Ошибка не кэшируется и не затирает прошлое значение навсегда.
	now = now.Add(2 * time.Minute)
	if _, err := c.Get(ctx, func(context.Context) (Facets, error) { return Facets{}, errors.New("db down") }); err == nil {
		t.Fatal("ошибка должна вернуться")
	}
	if f, _ := c.Get(ctx, load); f.Years[0].Year != 3 {
		t.Fatal("после ошибки — новая загрузка")
	}
	// Без TTL и nil — всегда load.
	var nilc *FacetCache
	before := calls
	_, _ = nilc.Get(ctx, load)
	_, _ = (&FacetCache{}).Get(ctx, load)
	if calls != before+2 {
		t.Fatal("без TTL кэш не используется")
	}
}
