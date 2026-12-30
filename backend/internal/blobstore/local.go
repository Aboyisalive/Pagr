// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Local is a BlobStore backed by a directory on local disk.
type Local struct {
	root string
}

var _ BlobStore = (*Local)(nil)

// NewLocal returns a Local store rooted at root, creating the directory
// (and parents) if needed.
func NewLocal(root string) (*Local, error) {
	if root == "" {
		return nil, fmt.Errorf("blobstore: root path is required")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("blobstore: resolve root %q: %w", root, err)
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, fmt.Errorf("blobstore: create root %q: %w", abs, err)
	}
	return &Local{root: abs}, nil
}

// resolve maps a key to an absolute path inside the store root, rejecting
// keys that are empty, absolute, or escape the root.
func (l *Local) resolve(key string) (string, error) {
	if key == "" || strings.ContainsRune(key, 0) || strings.ContainsRune(key, '\\') {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	cleaned := filepath.Clean(key)
	if cleaned == "." || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	for _, segment := range strings.Split(cleaned, string(filepath.Separator)) {
		if segment == ".." {
			return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	full := filepath.Join(l.root, cleaned)
	rel, err := filepath.Rel(l.root, full)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." {
		return "", fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	return full, nil
}

// Put implements BlobStore. The blob is written to a temporary file in the
// destination directory and renamed into place, so readers never observe a
// partially written blob.
func (l *Local) Put(ctx context.Context, key string, r io.Reader) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if r == nil {
		return 0, fmt.Errorf("blobstore: reader is required")
	}
	path, err := l.resolve(key)
	if err != nil {
		return 0, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return 0, fmt.Errorf("blobstore: create directory for %q: %w", key, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return 0, fmt.Errorf("blobstore: create temp file for %q: %w", key, err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName) // no-op after a successful rename
	}()

	written, err := io.Copy(tmp, r)
	if err != nil {
		return 0, fmt.Errorf("blobstore: write %q: %w", key, err)
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := tmp.Chmod(0o640); err != nil {
		return 0, fmt.Errorf("blobstore: chmod %q: %w", key, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("blobstore: close %q: %w", key, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return 0, fmt.Errorf("blobstore: store %q: %w", key, err)
	}
	return written, nil
}

// Get implements BlobStore.
func (l *Local) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := l.resolve(key)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %q", ErrNotExist, key)
		}
		return nil, fmt.Errorf("blobstore: open %q: %w", key, err)
	}
	return file, nil
}

// Ping reports whether the store root exists and is a directory
// (Phase 12 readyz). It does not write a probe file: readyz is hit
// often and must stay side-effect free.
func (l *Local) Ping(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(l.root)
	if err != nil {
		return fmt.Errorf("blobstore: stat root: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("blobstore: root %q is not a directory", l.root)
	}
	return nil
}

// Delete implements BlobStore. A missing blob is not an error.
func (l *Local) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := l.resolve(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("blobstore: delete %q: %w", key, err)
	}
	return nil
}
