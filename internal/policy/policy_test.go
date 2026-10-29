// Package policy содержит сквозные проверки правил спецификации.
package policy

import (
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/server"
)

const root = "../../"

// Флаги уровней выше текущего (матрица 1.3) выключены, и каждый флаг матрицы есть в config/flags.yaml.
func TestHigherLevelFlagsDisabled(t *testing.T) {
	f, err := flags.Load(root + "config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := flags.LevelNum(f.CurrentLevel)
	for name, fl := range f.Flags {
		lvl, _ := flags.LevelNum(fl.Level)
		if lvl > cur && fl.Default {
			t.Errorf("флаг %s уровня %s включён при текущем %s", name, fl.Level, f.CurrentLevel)
		}
	}
	md, err := os.ReadFile(root + "docs/spec/matrix-1.3.md")
	if err != nil {
		t.Fatal(err)
	}
	// Строки таблицы: | элемент | уровень | `флаг` | поведение |
	row := regexp.MustCompile("(?m)^\\|[^|]+\\|\\s*(L\\d)([^|]*)\\|\\s*`([a-z0-9_]+)`")
	seen := 0
	for _, m := range row.FindAllStringSubmatch(string(md), -1) {
		seen++
		name, qualified := m[3], strings.TrimSpace(m[2]) != ""
		fl, ok := f.Flags[name]
		if !ok {
			t.Errorf("флаг %s из матрицы 1.3 отсутствует в config/flags.yaml", name)
			continue
		}
		// «L1 в виде ручной подборки»: уровень относится к ручному варианту, флаг — к автоматическому.
		if !qualified && fl.Level != m[1] {
			t.Errorf("флаг %s: уровень в матрице %s, в flags.yaml %s", name, m[1], fl.Level)
		}
	}
	if seen == 0 {
		t.Fatal("в матрице 1.3 не найдено ни одного флага: формат таблицы изменился?")
	}

	// HTML главной с флагами из config/flags.yaml не содержит элементов старших уровней.
	rec := httptest.NewRecorder()
	server.New(server.Deps{Flags: f}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	body := rec.Body.String()
	for _, s := range []string{"Топ по оценкам", "Статьи", "★", "Войти", "Обратная связь", "/articles", "/login", "/top"} {
		if strings.Contains(body, s) {
			t.Errorf("на главной виден элемент старшего уровня: %q", s)
		}
	}
}

// Любой список с пагинацией обязан ограничивать per_page сверху.
// Наполняется в срезе 6 (каталог, поиск).
func TestPaginationUpperLimit(t *testing.T) {
	t.Skip("заготовка: пагинация появится в срезе 6")
}
