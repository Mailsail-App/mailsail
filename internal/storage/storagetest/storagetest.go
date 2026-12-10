// Package storagetest is the contract test suite every storage.Store
// implementation must pass.
package storagetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mailsail-app/mailsail/internal/storage"
)

// Run exercises the Store contract against s.
func Run(t *testing.T, s storage.Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("check", func(t *testing.T) {
		if err := s.Check(ctx); err != nil {
			t.Fatalf("Check: %v", err)
		}
	})

	t.Run("put get stat roundtrip", func(t *testing.T) {
		data := []byte("hello, 世界")
		key := "rt/aa/object-1"
		if err := s.Put(ctx, key, bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if got := mustGet(t, s, key); !bytes.Equal(got, data) {
			t.Fatalf("Get = %q, want %q", got, data)
		}
		info, err := s.Stat(ctx, key)
		if err != nil {
			t.Fatalf("Stat: %v", err)
		}
		if info.Size != int64(len(data)) || info.Key != key {
			t.Fatalf("Stat = %+v", info)
		}
	})

	t.Run("unknown size", func(t *testing.T) {
		data := []byte("streamed without a length")
		if err := s.Put(ctx, "rt/unknown-size", io.MultiReader(bytes.NewReader(data)), -1); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if got := mustGet(t, s, "rt/unknown-size"); !bytes.Equal(got, data) {
			t.Fatalf("Get = %q", got)
		}
	})

	t.Run("empty object", func(t *testing.T) {
		if err := s.Put(ctx, "rt/empty", strings.NewReader(""), 0); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if got := mustGet(t, s, "rt/empty"); len(got) != 0 {
			t.Fatalf("Get returned %d bytes", len(got))
		}
	})

	t.Run("large binary object", func(t *testing.T) {
		data := make([]byte, 6<<20) // above S3's 5 MiB part size
		if _, err := rand.Read(data); err != nil {
			t.Fatal(err)
		}
		if err := s.Put(ctx, "rt/large", bytes.NewReader(data), int64(len(data))); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if got := mustGet(t, s, "rt/large"); !bytes.Equal(got, data) {
			t.Fatal("large object corrupted")
		}
	})

	t.Run("overwrite", func(t *testing.T) {
		for _, v := range []string{"first", "second version"} {
			if err := s.Put(ctx, "rt/overwrite", strings.NewReader(v), int64(len(v))); err != nil {
				t.Fatalf("Put: %v", err)
			}
		}
		if got := mustGet(t, s, "rt/overwrite"); string(got) != "second version" {
			t.Fatalf("Get = %q", got)
		}
	})

	t.Run("missing key", func(t *testing.T) {
		if _, err := s.Get(ctx, "rt/missing"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get error = %v, want ErrNotFound", err)
		}
		if _, err := s.Stat(ctx, "rt/missing"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Stat error = %v, want ErrNotFound", err)
		}
		// A key prefix ("directory") is not an object.
		if err := s.Put(ctx, "rt/dir/child", strings.NewReader("x"), 1); err != nil {
			t.Fatalf("Put: %v", err)
		}
		if _, err := s.Get(ctx, "rt/dir"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get(prefix) error = %v, want ErrNotFound", err)
		}
		if _, err := s.Stat(ctx, "rt/dir"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Stat(prefix) error = %v, want ErrNotFound", err)
		}
	})

	t.Run("delete is idempotent", func(t *testing.T) {
		if err := s.Put(ctx, "rt/delete-me", strings.NewReader("x"), 1); err != nil {
			t.Fatalf("Put: %v", err)
		}
		for i := 0; i < 2; i++ {
			if err := s.Delete(ctx, "rt/delete-me"); err != nil {
				t.Fatalf("Delete #%d: %v", i+1, err)
			}
		}
		if _, err := s.Get(ctx, "rt/delete-me"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Get after delete = %v, want ErrNotFound", err)
		}
	})

	t.Run("failed put leaves nothing behind", func(t *testing.T) {
		boom := errors.New("boom")
		r := io.MultiReader(strings.NewReader("partial"), errReader{boom})
		if err := s.Put(ctx, "rt/failed", r, -1); err == nil {
			t.Fatal("Put succeeded with a failing reader")
		}
		if _, err := s.Stat(ctx, "rt/failed"); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("Stat after failed put = %v, want ErrNotFound", err)
		}
	})

	t.Run("invalid keys", func(t *testing.T) {
		for _, key := range []string{"", "/abs", "a/../b", "..", "a//b", "a/./b", "trailing/", `back\slash`, "nul\x00", ".tmp/x"} {
			if err := s.Put(ctx, key, strings.NewReader("x"), 1); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Put(%q) = %v, want ErrInvalidKey", key, err)
			}
			if _, err := s.Get(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Get(%q) = %v, want ErrInvalidKey", key, err)
			}
			if _, err := s.Stat(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Stat(%q) = %v, want ErrInvalidKey", key, err)
			}
			if err := s.Delete(ctx, key); !errors.Is(err, storage.ErrInvalidKey) {
				t.Errorf("Delete(%q) = %v, want ErrInvalidKey", key, err)
			}
		}
	})
}

func mustGet(t *testing.T, s storage.Store, key string) []byte {
	t.Helper()
	rc, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return data
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
