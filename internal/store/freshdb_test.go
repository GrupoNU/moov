package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/GrupoNU/moov/internal/store"
)

// A database of the test's own, for the few tests whose subject is the state of
// the whole database rather than the rows of one account.
//
// Every other store test shares MOOV_TEST_DATABASE_URL and scopes itself to an
// account it creates and deletes. That is the right discipline for behaviour,
// and the wrong one for two kinds of test:
//
//   - PLAN CANARIES. The planner costs an index by its size in pages, and the
//     shared tables carry the history of every test that ran before: each one
//     seeds rows and deletes them, and the btree pages those rows occupied stay
//     counted. Measured on the dev instance, the same 4,000-row fixture put
//     message_state_cover at 43 pages on a fresh database and at 126 after a
//     full package run — larger than the primary key and the heap together, so
//     the planner rightly stopped choosing it. A canary on the shared tables is
//     measuring the suite's history, which is why it passed or failed by order.
//   - FIRST-INSTALL BEHAVIOUR. Migration 0001 creates extensions, and whether
//     it does so correctly is only observable where they do not exist yet.
//
// CREATE DATABASE needs the CREATEDB privilege. The CI service container and
// `make db-up` both run as the bootstrap superuser, so these tests run there; a
// contributor pointing the suite at a restricted role is told why they skipped.

var freshDBCounter atomic.Int64

// freshDatabase creates an empty database on the test server and returns its
// DSN. The database is dropped when the test finishes.
func freshDatabase(t *testing.T) string {
	t.Helper()

	admin := openTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	var canCreate bool
	if err := admin.QueryRowContext(ctx,
		`SELECT rolcreatedb OR rolsuper FROM pg_roles WHERE rolname = current_user`,
	).Scan(&canCreate); err != nil {
		t.Fatalf("reading role privileges: %v", err)
	}
	if !canCreate {
		t.Skipf("the role in %s lacks CREATEDB; this test needs a database of its own "+
			"(CI and `make db-up` run as a superuser)", testDBEnv)
	}

	name := fmt.Sprintf("moovtest_%d_%d", time.Now().UnixNano(), freshDBCounter.Add(1))
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("CREATE DATABASE %s: %v", name, err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancelCleanup()
		// FORCE: a pool the test opened may still hold an idle connection when
		// cleanups run in reverse order.
		if _, err := admin.ExecContext(cleanupCtx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Logf("cleanup: dropping %s: %v", name, err)
		}
	})

	u, err := url.Parse(dsnFromEnv(t))
	if err != nil {
		t.Fatalf("parsing %s: %v", testDBEnv, err)
	}
	u.Path = "/" + name
	return u.String()
}

// freshStore is testStore on a database of the test's own: migrated from zero,
// holding nothing but what the test seeds.
func freshStore(t *testing.T) *store.Store {
	t.Helper()

	dsn := freshDatabase(t)
	migrateDSN(t, dsn)

	s, err := store.Open(context.Background(), store.Config{
		DSN:              dsn,
		MaxConns:         8,
		AnalyticMaxConns: 2,
	})
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// migrateDSN applies every migration to the database dsn names, over a single
// connection so that a search_path carried in the DSN holds for all of them.
func migrateDSN(t *testing.T, dsn string) {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := store.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
}

func dsnFromEnv(t *testing.T) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv(testDBEnv))
	if dsn == "" {
		t.Skipf("%s is not set", testDBEnv)
	}
	return dsn
}
