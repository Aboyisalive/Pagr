// SPDX-License-Identifier: AGPL-3.0-only

// Package blobstore stores uploaded blobs behind a small interface so the
// API can run on local disk now and S3-compatible storage later (build plan
// section 2.1). Keys are server-generated relative paths such as
// "sources/<id>/file.pdf"; user-supplied keys are never trusted.
package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// ErrInvalidKey is returned when a blob key is empty, absolute, or escapes
// the store root via ".." segments or similar tricks.
var ErrInvalidKey = errors.New("blobstore: invalid key")

// ErrNotExist is returned by Get when no blob exists for a key.
var ErrNotExist = errors.New("blobstore: blob does not exist")

// validateKey rejects keys that are empty, contain NUL or a backslash,
// are absolute, clean to ".", or contain a ".." segment after cleaning.
// It is shared by every driver so a key accepted by one store means the
// same on another (important for the local -> Supabase migration, where
// keys copied verbatim must validate identically on both sides).
func validateKey(key string) error {
	if key == "" || strings.ContainsRune(key, 0) || strings.ContainsRune(key, '\\') {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	cleaned := path.Clean(key)
	if cleaned == "." || path.IsAbs(cleaned) {
		return fmt.Errorf("%w: %q", ErrInvalidKey, key)
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if segment == ".." {
			return fmt.Errorf("%w: %q", ErrInvalidKey, key)
		}
	}
	return nil
}

// BlobStore is the storage contract used by ingestion.
type BlobStore interface {
	// Put stores the contents of r under key, overwriting any existing
	// blob, and returns the number of bytes stored.
	Put(ctx context.Context, key string, r io.Reader) (int64, error)
	// Get opens the blob stored under key for reading. The caller must
	// close the returned reader.
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	// Delete removes the blob under key. Deleting a missing key is not
	// an error, so cleanup paths can call it unconditionally.
	Delete(ctx context.Context, key string) error
	// Exists reports whether a blob is stored under key. A missing key
	// reports (false, nil); an invalid key reports ErrInvalidKey.
	Exists(ctx context.Context, key string) (bool, error)
}
