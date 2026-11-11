// Package flags загружает feature flags матрицы 1.3 из config/flags.yaml.
package flags

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Flag — один флаг матрицы 1.3.
type Flag struct {
	Level   string `yaml:"level"`
	Default bool   `yaml:"default"`
	Element string `yaml:"element"`
	// Exception — письменное исключение по docs/spec/rules.md (путь к ADR: риск, компенсирующие меры,
	// ответственный, срок, план устранения), разрешающее включить флаг уровня выше current_level.
	// ExceptionUntil — последний день действия (YYYY-MM-DD). Без исключения такой флаг обязан быть выключен.
	Exception      string `yaml:"exception"`
	ExceptionUntil string `yaml:"exception_until"`
}

// AboveLevel — уровень флага выше текущего.
func (f File) AboveLevel(name string) bool {
	cur, _ := LevelNum(f.CurrentLevel)
	lvl, _ := LevelNum(f.Flags[name].Level)
	return lvl > cur
}

// File — содержимое config/flags.yaml.
type File struct {
	CurrentLevel string          `yaml:"current_level"`
	Flags        map[string]Flag `yaml:"flags"`
}

// Load читает и проверяет файл флагов.
func Load(path string) (File, error) {
	var f File
	b, err := os.ReadFile(path)
	if err != nil {
		return f, err
	}
	dec := yaml.NewDecoder(strings.NewReader(string(b)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	if _, err := LevelNum(f.CurrentLevel); err != nil {
		return f, err
	}
	for name, fl := range f.Flags {
		if _, err := LevelNum(fl.Level); err != nil {
			return f, fmt.Errorf("флаг %s: %w", name, err)
		}
		if (fl.Exception == "") != (fl.ExceptionUntil == "") {
			return f, fmt.Errorf("флаг %s: exception и exception_until задаются вместе", name)
		}
		if fl.ExceptionUntil != "" {
			if _, err := time.Parse(time.DateOnly, fl.ExceptionUntil); err != nil {
				return f, fmt.Errorf("флаг %s: exception_until: %w", name, err)
			}
		}
		// Правило уровней (docs/spec/rules.md): включённый флаг выше current_level — только с письменным исключением.
		if fl.Default && f.AboveLevel(name) && fl.Exception == "" {
			return f, fmt.Errorf("флаг %s уровня %s включён при текущем %s без письменного исключения", name, fl.Level, f.CurrentLevel)
		}
	}
	return f, nil
}

// LevelNum превращает "L0".."L5" в число.
func LevelNum(l string) (int, error) {
	n, err := strconv.Atoi(strings.TrimPrefix(l, "L"))
	if err != nil || !strings.HasPrefix(l, "L") || n < 0 || n > 5 {
		return 0, fmt.Errorf("неверный уровень %q", l)
	}
	return n, nil
}

// Enabled сообщает, включён ли флаг; неизвестный флаг выключен.
func (f File) Enabled(name string) bool {
	return f.Flags[name].Default
}
