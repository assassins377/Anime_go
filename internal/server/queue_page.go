package server

import (
	"errors"
	"net/url"
	"strconv"

	"goanime/internal/manage"
)

// errQueueCursor — неверный before/after (не целое ≥ 1) или оба параметра сразу.
var errQueueCursor = errors.New("неверный курсор страницы")

// parseQueueCursor разбирает keyset-курсор очереди: before — старше (id <), after — новее (id >).
// Пустые значения — первая страница. Оба сразу или значение вне 1…MaxInt64 — ошибка.
func parseQueueCursor(beforeS, afterS string) (before, after int64, err error) {
	parse := func(s string) (int64, error) {
		if s == "" {
			return 0, nil
		}
		n, e := strconv.ParseInt(s, 10, 64)
		if e != nil || n < 1 {
			return 0, errQueueCursor
		}
		return n, nil
	}
	if before, err = parse(beforeS); err != nil {
		return 0, 0, err
	}
	if after, err = parse(afterS); err != nil {
		return 0, 0, err
	}
	if before > 0 && after > 0 {
		return 0, 0, errQueueCursor
	}
	return before, after, nil
}

// queueListStatus — фильтр статуса очереди: пустой параметр даёт def (обычно «open»),
// «all» — все статусы (в SQL уходит пустая строка).
func queueListStatus(v, def string) string {
	switch v {
	case "":
		return def
	case "all":
		return ""
	default:
		return v
	}
}

// queuePageURL собирает адрес страницы очереди, сохраняя фильтры из q.
func queuePageURL(path string, q url.Values, before, after int64) string {
	v := url.Values{}
	for k, vs := range q {
		v[k] = append([]string(nil), vs...)
	}
	v.Del("before")
	v.Del("after")
	if before > 0 {
		v.Set("before", strconv.FormatInt(before, 10))
	}
	if after > 0 {
		v.Set("after", strconv.FormatInt(after, 10))
	}
	if enc := v.Encode(); enc != "" {
		return path + "?" + enc
	}
	return path
}

// queuePager — ссылки «Назад»/«Дальше» для страницы из n строк (уже в порядке id DESC).
// firstID и lastID — крайние id этой страницы. before/after — курсор запроса.
func queuePager(path string, q url.Values, n int, firstID, lastID, before, after int64) (prev, next string) {
	if n == 0 {
		return "", ""
	}
	full := n == manage.PageSize
	if after > 0 {
		if full {
			prev = queuePageURL(path, q, 0, firstID)
		}
		next = queuePageURL(path, q, lastID, 0)
		return prev, next
	}
	if before > 0 {
		prev = queuePageURL(path, q, 0, firstID)
	}
	if full {
		next = queuePageURL(path, q, lastID, 0)
	}
	return prev, next
}
