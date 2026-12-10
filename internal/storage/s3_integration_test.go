//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/mailsail-app/mailsail/internal/config"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/storage/storagetest"
	"github.com/mailsail-app/mailsail/internal/testutil"
)

// M0 acceptance: the S3 (MinIO) backend passes the same contract suite as
// the local-disk backend (see TestLocalContract).
func TestS3Contract(t *testing.T) {
	ctx := context.Background()
	cfg := testutil.StartMinio(t)

	// Without CreateBucket a missing bucket is reported by Check, not created.
	missing, err := storage.NewS3(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := missing.Check(ctx); err == nil {
		t.Fatal("Check passed although the bucket does not exist")
	}

	cfg.CreateBucket = true
	s, err := storage.Open(ctx, config.Storage{Kind: config.StorageS3, S3: cfg})
	if err != nil {
		t.Fatal(err)
	}
	storagetest.Run(t, s)

	// Opening again with CreateBucket on an existing bucket is fine.
	if _, err := storage.NewS3(ctx, cfg); err != nil {
		t.Fatalf("reopen: %v", err)
	}
}

func TestS3CheckFailsWhenUnreachable(t *testing.T) {
	s, err := storage.NewS3(context.Background(), config.S3{
		Endpoint: "http://127.0.0.1:1", Region: "us-east-1", Bucket: "b",
		AccessKeyID: "id", SecretAccessKey: "secret", PathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(context.Background()); err == nil {
		t.Fatal("Check passed against a closed port")
	}
}
