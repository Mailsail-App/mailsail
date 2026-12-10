package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Local stores objects as files under a root directory. Writes go to a
// temporary file that is fsynced and then renamed into place, so a crash
// never leaves a partial object visible.
type Local struct {
	root string
	tmp  string
}

// NewLocal creates the root directory if needed and returns the store.
func NewLocal(root string) (*Local, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("storage: resolve %q: %w", root, err)
	}
	l := &Local{root: abs, tmp: filepath.Join(abs, ".tmp")}
	if err := os.MkdirAll(l.tmp, 0o750); err != nil {
		return nil, fmt.Errorf("storage: create %q: %w", abs, err)
	}
	return l, nil
}

func (l *Local) path(key string) (string, error) {
	if err := ValidateKey(key); err != nil {
		return "", err
	}
	return filepath.Join(l.root, filepath.FromSlash(key)), nil
}

// Put implements Store.
func (l *Local) Put(ctx context.Context, key string, r io.Reader, size int64) (err error) {
	dst, err := l.path(key)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(l.tmp, "put-*")
	if err != nil {
		return fmt.Errorf("storage: create temp file: %w", err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
		}
	}()

	n, err := io.Copy(f, &ctxReader{ctx: ctx, r: r})
	if err != nil {
		return fmt.Errorf("storage: write %q: %w", key, err)
	}
	if size >= 0 && n != size {
		return fmt.Errorf("storage: write %q: got %d bytes, expected %d", key, n, size)
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("storage: sync %q: %w", key, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("storage: close %q: %w", key, err)
	}
	dir := filepath.Dir(dst)
	if err = os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("storage: create directory for %q: %w", key, err)
	}
	if err = os.Rename(f.Name(), dst); err != nil {
		return fmt.Errorf("storage: commit %q: %w", key, err)
	}
	// Persist the rename itself. Best effort: not every filesystem supports
	// fsync on directories.
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// Get implements Store.
func (l *Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
	p, err := l.path(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, mapNotExist(key, err)
	}
	if st, err := f.Stat(); err != nil || st.IsDir() {
		_ = f.Close()
		return nil, ErrNotFound
	}
	return f, nil
}

// Stat implements Store.
func (l *Local) Stat(_ context.Context, key string) (Info, error) {
	p, err := l.path(key)
	if err != nil {
		return Info{}, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return Info{}, mapNotExist(key, err)
	}
	if st.IsDir() {
		return Info{}, ErrNotFound
	}
	return Info{Key: key, Size: st.Size()}, nil
}

// Delete implements Store.
func (l *Local) Delete(_ context.Context, key string) error {
	p, err := l.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("storage: delete %q: %w", key, err)
	}
	return nil
}

// Check implements Store by proving the root is writable.
func (l *Local) Check(_ context.Context) error {
	f, err := os.CreateTemp(l.tmp, "check-*")
	if err != nil {
		return fmt.Errorf("storage: root not writable: %w", err)
	}
	name := f.Name()
	_ = f.Close()
	return os.Remove(name)
}

func mapNotExist(key string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotFound
	}
	return fmt.Errorf("storage: open %q: %w", key, err)
}

// ctxReader aborts a copy when the context is cancelled.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
