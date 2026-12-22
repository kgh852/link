package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/kgh852/link/internal/store"
	"github.com/kgh852/link/internal/store/storetest"
)

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	return storetest.New(t).URL
}

func open(t *testing.T, databaseURL string) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestMigrateCreatesSchema(t *testing.T) {
	s := open(t, testDatabaseURL(t))

	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"links", "files", "clicks"} {
		var exists bool
		if err := s.Pool().QueryRow(t.Context(), "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("table %s missing", table)
		}
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := open(t, testDatabaseURL(t))

	for range 2 {
		if err := s.Migrate(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConcurrentMigrationsApplyOnce(t *testing.T) {
	databaseURL := testDatabaseURL(t)
	replicas := []*store.Store{open(t, databaseURL), open(t, databaseURL), open(t, databaseURL)}

	var wg sync.WaitGroup
	errs := make([]error, len(replicas))
	for i, s := range replicas {
		wg.Go(func() { errs[i] = s.Migrate(t.Context()) })
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatalf("concurrent migrate: %v", err)
	}
	var applied int
	if err := replicas[0].Pool().QueryRow(t.Context(),
		"SELECT count(*) FROM goose_db_version WHERE version_id > 0").Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != store.MigrationCount() {
		t.Errorf("applied %d migrations, want %d", applied, store.MigrationCount())
	}
}

func TestSchemaRejectsURLLinkWithoutTarget(t *testing.T) {
	s := open(t, testDatabaseURL(t))
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	_, err := s.Pool().Exec(t.Context(), "INSERT INTO links (code, kind) VALUES ('abc', 'url')")

	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("got %v, want check_violation", err)
	}
}

func TestOpenFailsFastWhenDatabaseIsUnreachable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	_, err := store.Open(ctx, "postgres://link:link@127.0.0.1:1/link?connect_timeout=2")

	if err == nil {
		t.Fatal("expected error")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("Open took %v", elapsed)
	}
}

func TestPingReportsUnavailableDatabase(t *testing.T) {
	databaseURL := testDatabaseURL(t)
	s := open(t, databaseURL)
	if err := s.Ping(t.Context()); err != nil {
		t.Fatalf("ping healthy database: %v", err)
	}

	s.Close()

	if err := s.Ping(t.Context()); err == nil {
		t.Error("ping after close succeeded, want error")
	}
}
