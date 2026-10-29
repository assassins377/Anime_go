// Package dbfiles встраивает миграции goose и seed в бинарник.
package dbfiles

import "embed"

// Migrations — SQL-миграции goose (db/migrations).
//
//go:embed migrations/*.sql
var Migrations embed.FS

// Seed — тестовые данные для разработки (вымышленные тайтлы).
//
//go:embed seed/seed.sql
var Seed string
