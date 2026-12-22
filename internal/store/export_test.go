package store

import (
	"io/fs"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kgh852/link/migrations"
)

func (s *Store) Pool() *pgxpool.Pool {
	return s.pool
}

func MigrationCount() int {
	files, _ := fs.Glob(migrations.FS, "*.sql")
	return len(files)
}
