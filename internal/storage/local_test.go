package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/config"
	"github.com/mailsail-app/mailsail/internal/storage"
	"github.com/mailsail-app/mailsail/internal/storage/storagetest"
)

func TestLocalContract(t *testing.T) {
	s, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	storagetest.Run(t, s)
}

func TestLocalLeavesNoTempFilesBehind(t *testing.T) {
	root := t.TempDir()
	s, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := s.Put(ctx, "a/b", strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
	// Declared size does not match the content: must fail and clean up.
	if err := s.Put(ctx, "a/short", strings.NewReader("abc"), 10); err == nil {
		t.Fatal("Put accepted a size mismatch")
	}
	if _, err := s.Stat(ctx, "a/short"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("Stat = %v, want ErrNotFound", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, ".tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%d temp files left behind", len(entries))
	}
}

func TestLocalPutHonoursCancellation(t *testing.T) {
	s, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Put(ctx, "k", strings.NewReader("data"), 4); !errors.Is(err, context.Canceled) {
		t.Fatalf("Put = %v, want context.Canceled", err)
	}
}

func TestLocalCheckFailsWhenRootIsGone(t *testing.T) {
	root := filepath.Join(t.TempDir(), "store")
	s, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(context.Background()); err == nil {
		t.Fatal("Check passed with the root directory removed")
	}
}

func TestOpen(t *testing.T) {
	ctx := context.Background()
	s, err := storage.Open(ctx, config.Storage{Kind: config.StorageLocal, LocalPath: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.(*storage.Local); !ok {
		t.Fatalf("Open returned %T", s)
	}
	if _, err := storage.Open(ctx, config.Storage{Kind: "ftp"}); err == nil {
		t.Fatal("Open accepted an unknown kind")
	}
	if _, err := storage.Open(ctx, config.Storage{Kind: config.StorageS3, S3: config.S3{Endpoint: "://bad"}}); err == nil {
		t.Fatal("Open accepted an invalid S3 endpoint")
	}
}
