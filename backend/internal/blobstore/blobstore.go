// SPDX-License-Identifier: AGPL-3.0-only

// Package blobstore stores uploaded blobs behind a small interface so the
// API can run on local disk now and S3-compatible storage later (build plan
// section 2.1). Keys are server-generated relative paths such as
// "sources/<id>/file.pdf"; user-supplied keys are never trusted.
package blobstore

import (
	"context"
	"errors"
	"io"
)

// ErrInvalidKey is returned when a blob key is empty, absolute, or escapes
// the store root via ".." segments or similar tricks.
var ErrInvalidKey = errors.New("blobstore: invalid key")

// ErrNotExist is returned by Get when no blob exists for a key.
var ErrNotExist = errors.New("blobstore: blob does not exist")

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
}
