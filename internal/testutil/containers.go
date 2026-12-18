//go:build integration

// Package testutil starts throwaway PostgreSQL and MinIO containers for
// integration tests (run with `-tags integration`; needs Docker).
package testutil

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcexec "github.com/testcontainers/testcontainers-go/exec"
	tcminio "github.com/testcontainers/testcontainers-go/modules/minio"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/mailsail-app/mailsail/internal/config"
)

// Images under test. PostgreSQL 16 is the oldest version Mailsail supports;
// MAILSAIL_TEST_POSTGRES_IMAGE runs the tests against another one (CI also
// runs them on the newest release).
const (
	defaultPostgresImage = "postgres:16-alpine"
	MinioImage           = "cgr.dev/chainguard/minio:latest"
)

// PostgresImage is the PostgreSQL image the tests run.
func PostgresImage() string {
	if img := os.Getenv("MAILSAIL_TEST_POSTGRES_IMAGE"); img != "" {
		return img
	}
	return defaultPostgresImage
}

// Postgres is a running throwaway database.
type Postgres struct {
	URL       string
	Container *tcpostgres.PostgresContainer
}

// StartPostgres runs an empty PostgreSQL and removes it when the test ends.
func StartPostgres(t *testing.T) *Postgres {
	t.Helper()
	ctx := context.Background()
	ctr, err := tcpostgres.Run(ctx, PostgresImage(),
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

var (
	sharedMu  sync.Mutex
	sharedURL string
	sharedSeq int
)

// RunWithPostgres is a TestMain body: it starts one PostgreSQL for the whole
// package, runs the tests and removes the container. Tests get their own
// empty, migrated database from NewDatabase.
func RunWithPostgres(m *testing.M) int {
	ctx := context.Background()
	// An existing server (a superuser URL), for machines without Docker.
	if u := os.Getenv("MAILSAIL_TEST_DATABASE_URL"); u != "" {
		sharedURL = u
		return m.Run()
	}
	ctr, err := tcpostgres.Run(ctx, PostgresImage(),
		tcpostgres.WithDatabase("mailsail"),
		tcpostgres.WithUsername("mailsail"),
		tcpostgres.WithPassword("mailsail"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		return 1
	}
	defer func() { _ = testcontainers.TerminateContainer(ctr) }()
	sharedURL, err = ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		fmt.Fprintln(os.Stderr, "postgres connection string:", err)
		return 1
	}
	return m.Run()
}

// NewDatabase creates a fresh database on the package's shared PostgreSQL
// and returns its URL. The caller migrates it.
func NewDatabase(t *testing.T) string {
	t.Helper()
	sharedMu.Lock()
	defer sharedMu.Unlock()
	if sharedURL == "" {
		t.Fatal("testutil.NewDatabase needs TestMain to call testutil.RunWithPostgres")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, sharedURL)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer admin.Close()
	sharedSeq++
	name := fmt.Sprintf("t%d_%d", os.Getpid(), sharedSeq)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(sharedURL)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// CPUTime is how much CPU the database's container has used so far, read
// from its cgroup (v2, or v1 as a fallback).
func (p *Postgres) CPUTime(ctx context.Context) (time.Duration, error) {
	code, r, err := p.Container.Exec(ctx, []string{"sh", "-c", "cat /sys/fs/cgroup/cpu.stat 2>/dev/null || echo usage_nsec $(cat /sys/fs/cgroup/cpuacct/cpuacct.usage)"}, tcexec.Multiplexed())
	if err != nil || code != 0 {
		return 0, fmt.Errorf("read the container's CPU time: %d %v", code, err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		n, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "usage_usec":
			return time.Duration(n) * time.Microsecond, nil
		case "usage_nsec":
			return time.Duration(n), nil
		}
	}
	return 0, fmt.Errorf("no CPU time in %q", out)
}
