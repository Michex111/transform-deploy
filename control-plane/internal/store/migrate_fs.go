package store

import (
	"io/fs"

	"github.com/pressly/goose/v3/lock"
)

func subFS() fs.FS {
	sub, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		panic(err) // the directory is embedded at build time
	}
	return sub
}

func mustLocker() lock.SessionLocker {
	l, err := lock.NewPostgresSessionLocker()
	if err != nil {
		panic(err)
	}
	return l
}

// Migrations exposes the embedded migration files (tests round-trip them).
func Migrations() fs.FS { return subFS() }
