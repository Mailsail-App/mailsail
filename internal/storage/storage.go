// Package storage abstracts the object store that holds raw messages,
// attachments and drive files. Two backends implement Store: local disk and
// any S3-compatible service. Both must pass storagetest.Run.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mailsail-app/mailsail/internal/config"
)

// ErrNotFound is returned by Get and Stat when the key does not exist.
var ErrNotFound = errors.New("storage: object not found")

// ErrInvalidKey is returned when a key is empty or could escape the store.
var ErrInvalidKey = errors.New("storage: invalid key")

// Info describes a stored object.
type Info struct {
	Key  string
	Size int64
}

// Store is the object storage contract.
type Store interface {
	// Put stores the content of r under key, replacing any existing object.
	// size is the exact content length, or -1 if unknown. Put returns only
	// after the object is durable; on error nothing is visible under key.
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	// Get opens the object for reading. The caller must close it.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Stat returns the object's metadata.
	Stat(ctx context.Context, key string) (Info, error)
	// Delete removes the object. Deleting a missing key is not an error.
	Delete(ctx context.Context, key string) error
	// Check reports whether the store is currently usable (readiness probe).
	Check(ctx context.Context) error
}

// Open builds the Store selected by cfg.
func Open(ctx context.Context, cfg config.Storage) (Store, error) {
	switch cfg.Kind {
	case config.StorageLocal:
		return NewLocal(cfg.LocalPath)
	case config.StorageS3:
		return NewS3(ctx, cfg.S3)
	default:
		return nil, fmt.Errorf("storage: unknown kind %q", cfg.Kind)
	}
}

// ValidateKey accepts slash-separated keys such as "ab/cd/abcdef". It
// rejects anything that could address a path outside the store.
func ValidateKey(key string) error {
	if key == "" || len(key) > 1024 || strings.ContainsAny(key, "\\\x00") {
		return ErrInvalidKey
	}
	for _, seg := range strings.Split(key, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasPrefix(seg, ".tmp") {
			return ErrInvalidKey
		}
	}
	return nil
}
