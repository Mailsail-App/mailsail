//go:build integration

package db_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mailsail-app/mailsail/internal/db"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

// M0 acceptance: `mailsail migrate up` is repeatable and succeeds on both an
// empty and an already-migrated database.
func TestMigrateIsRepeatable(t *testing.T) {
	ctx := context.Background()
	pg := testutil.StartPostgres(t)
	pool, err := db.Open(ctx, pg.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	// Before: everything pending.
	before, err := db.Status(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) == 0 {
		t.Fatal("no migrations embedded")
	}
	for _, s := range before {
		if s.Applied {
			t.Fatalf("%s applied on an empty database", s.Name)
		}
	}

	// Empty database.
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate empty database: %v", err)
	}
	schema := snapshot(t, pool)

	// Already-migrated database, twice more.
	for i := 0; i < 2; i++ {
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatalf("re-run #%d: %v", i+1, err)
		}
	}
	if again := snapshot(t, pool); again != schema {
		t.Fatalf("re-running migrations changed the schema:\nbefore: %s\nafter:  %s", schema, again)
	}

	after, err := db.Status(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range after {
		if !s.Applied {
			t.Errorf("%s still pending after migrate", s.Name)
		}
	}

	// The application extension and the queue tables both exist.
	var trgm, riverJob bool
	if err := pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm'),
		to_regclass('river_job') IS NOT NULL`).Scan(&trgm, &riverJob); err != nil {
		t.Fatal(err)
	}
	if !trgm || !riverJob {
		t.Fatalf("pg_trgm=%v river_job=%v, want both true", trgm, riverJob)
	}
}

// Several instances starting together must not race each other's migrations.
func TestMigrateConcurrently(t *testing.T) {
	ctx := context.Background()
	pg := testutil.StartPostgres(t)
	// A pool smaller than the number of instances: waiting for the migration
	// lock must not consume the connections the lock holder needs.
	pool, err := db.Open(ctx, pg.URL+"&pool_max_conns=2")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = db.Migrate(ctx, pool)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("instance %d: %v", i, err)
		}
	}
}

func TestOpenErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := db.Open(ctx, "postgres://u:hunter2@127.0.0.1:1/x?connect_timeout=2"); err == nil {
		t.Fatal("Open succeeded against a closed port")
	} else if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error leaks the password: %v", err)
	}
	if _, err := db.Open(ctx, "postgres://u:hunter2@host:notaport/x"); err == nil {
		t.Fatal("Open accepted a malformed URL")
	} else if strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("error leaks the password: %v", err)
	}
}

// snapshot fingerprints the schema: every column of every table, plus the
// applied migration versions of both migrators.
func snapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var out string
	err := pool.QueryRow(context.Background(), `SELECT
		(SELECT string_agg(table_name || '.' || column_name || ':' || data_type, ',' ORDER BY table_name, ordinal_position)
		   FROM information_schema.columns WHERE table_schema = 'public')
		|| ' goose=' || (SELECT string_agg(version_id::text, ',' ORDER BY id) FROM goose_db_version)
		|| ' river=' || (SELECT string_agg(version::text, ',' ORDER BY version) FROM river_migration)`).Scan(&out)
	if err != nil {
		t.Fatalf("snapshot schema: %v", err)
	}
	return out
}
