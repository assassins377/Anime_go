// Package trending считает уникальные просмотры для блока «В тренде» (ADR 0040).
package trending

import (
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"time"
)

const (
	// PeriodDays — окно рейтинга на главной (последние календарные сутки UTC, включая сегодня).
	PeriodDays = 7
	// EventRetainDays — сырые события старше этого удаляются (views-purge, ADR 0040).
	EventRetainDays = 30
	// DailyRetainDays — суточные агрегаты (ADR 0060: окно статистики до 90 дней).
	DailyRetainDays = 90
	// RetainDays сохранён как синоним EventRetainDays для старых ссылок.
	RetainDays = EventRetainDays
	// Limit — карточек в блоке (как у ручной подборки).
	Limit = 6
	// KeySize — длина APP_VIEW_KEY.
	KeySize = 32
)

// Hash считает HMAC-SHA256(HMAC(key, YYYY-MM-DD UTC), "v:"+userID). Не включает IP.
// Один и тот же зритель в разные дни даёт разный хеш; связать дни по таблице нельзя.
func Hash(key []byte, day time.Time, userID int64) []byte {
	if len(key) != KeySize || userID <= 0 {
		return nil
	}
	saltMac := hmac.New(sha256.New, key)
	saltMac.Write([]byte(day.UTC().Format("2006-01-02")))
	mac := hmac.New(sha256.New, saltMac.Sum(nil))
	fmt.Fprintf(mac, "v:%d", userID)
	return mac.Sum(nil)
}

// TodayUTC — текущая дата UTC без времени.
func TodayUTC() time.Time {
	now := time.Now().UTC()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}
