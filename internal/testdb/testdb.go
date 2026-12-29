// Package testdb creates a fresh schema per integration test, including on parallel runs.
package testdb

import (
	"context"
	"crypto/rand"
	"github.com/jackc/pgx/v5/pgxpool"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func New(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	name := "test_" + rand.Text()
	cfg.ConnConfig.RuntimeParams["search_path"] = name
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "create schema "+name); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		defer db.Close()
		if _, err := db.Exec(ctx, "drop schema "+name+" cascade"); err != nil {
			t.Error(err)
		}
	})
	_, file, _, _ := runtime.Caller(0)
	for _, path := range []string{"schema.sql", "internal/build/schema.sql"} {
		b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "../..", path))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	return db
}
