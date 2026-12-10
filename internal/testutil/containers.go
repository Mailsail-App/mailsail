//go:build integration

// Package testutil starts throwaway PostgreSQL and MinIO containers for
// integration tests (run with `-tags integration`; needs Docker).
package testutil

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcminio "github.com/testcontainers/testcontainers-go/modules/minio"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/mailsail-app/mailsail/internal/config"
)

// Images under test. PostgreSQL 16 is the oldest version Mailsail supports.
const (
	PostgresImage = "postgres:16-alpine"
	MinioImage    = "cgr.dev/chainguard/minio:latest"
)

// Postgres is a running throwaway database.
type Postgres struct {
	URL       string
	Container *tcpostgres.PostgresContainer
}

// StartPostgres runs an empty PostgreSQL and removes it when the test ends.
func StartPostgres(t *testing.T) *Postgres {
	t.Helper()
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, PostgresImage,
		tcpostgres.WithDatabase("mailsail"),
		tcpostgres.WithUsername("mailsail"),
		tcpostgres.WithPassword("mailsail"),
		tcpostgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	url, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatalf("postgres connection string: %v", err)
	}
	return &Postgres{URL: url, Container: ctr}
}

// Pool opens a pool on the database and closes it when the test ends.
func (p *Postgres) Pool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, p.URL)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	return pool
}

// StartMinio runs MinIO and returns S3 settings for it (bucket not created).
func StartMinio(t *testing.T) config.S3 {
	t.Helper()
	ctx := context.Background()
	ctr, err := tcminio.Run(ctx, MinioImage)
	testcontainers.CleanupContainer(t, ctr)
	if err != nil {
		t.Fatalf("start minio: %v", err)
	}
	endpoint, err := ctr.ConnectionString(ctx)
	if err != nil {
		t.Fatalf("minio endpoint: %v", err)
	}
	return config.S3{
		Endpoint:        "http://" + endpoint,
		Region:          "us-east-1",
		Bucket:          "mailsail-test",
		AccessKeyID:     ctr.Username,
		SecretAccessKey: ctr.Password,
		PathStyle:       true,
	}
}
