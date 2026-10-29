// Package migrate оборачивает goose над встроенными миграциями.
package migrate

import (
	"database/sql"
	"io/fs"

	"github.com/pressly/goose/v3"

	dbfiles "goanime/db"
)

// NewProvider создаёт goose-провайдер на встроенных миграциях db/migrations.
func NewProvider(db *sql.DB) (*goose.Provider, error) {
	sub, err := fs.Sub(dbfiles.Migrations, "migrations")
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectPostgres, db, sub)
}
