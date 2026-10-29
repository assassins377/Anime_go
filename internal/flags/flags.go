// Package flags загружает feature flags матрицы 1.3 из config/flags.yaml.
package flags

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Flag — один флаг матрицы 1.3.
type Flag struct {
	Level   string `yaml:"level"`
	Default bool   `yaml:"default"`
	Element string `yaml:"element"`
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
