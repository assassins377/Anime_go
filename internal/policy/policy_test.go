// Package policy содержит сквозные проверки правил спецификации.
// Заготовки наполняются в следующих срезах (см. PLAN_L0_L1.md, срез 1б).
package policy

import "testing"

// Флаги уровней выше текущего (матрица 1.3) должны быть выключены по умолчанию.
// Наполняется в срезе 3 (config/flags.yaml) и срезе 5 (HTML главной).
func TestHigherLevelFlagsDisabled(t *testing.T) {
	t.Skip("заготовка: config/flags.yaml появится в срезе 3")
}

// Любой список с пагинацией обязан ограничивать per_page сверху.
// Наполняется в срезе 6 (каталог, поиск).
func TestPaginationUpperLimit(t *testing.T) {
	t.Skip("заготовка: пагинация появится в срезе 6")
}
