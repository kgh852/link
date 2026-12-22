package storetest

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

type Database struct {
	URL      string
	Name     string
	AdminURL string
}

func New(t *testing.T) Database {
	t.Helper()
	admin := os.Getenv("LINK_TEST_DATABASE_URL")
	if admin == "" {
		t.Skip("LINK_TEST_DATABASE_URL not set")
	}

	name := "link_test_" + rand.Text()[:10]
	Exec(t, admin, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	t.Cleanup(func() { Exec(t, admin, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)") })

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return Database{URL: u.String(), Name: name, AdminURL: admin}
}

func (d Database) CutConnections(t *testing.T) {
	t.Helper()
	Exec(t, d.AdminURL, "ALTER DATABASE "+pgx.Identifier{d.Name}.Sanitize()+" ALLOW_CONNECTIONS false")
	Exec(t, d.AdminURL, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", d.Name)
}

func Exec(t *testing.T, databaseURL, sql string, args ...any) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}
