// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestStore(t *testing.T) (*Local, string) {
	t.Helper()
	root := t.TempDir()
	store, err := NewLocal(root)
	require.NoError(t, err)
	return store, root
}

func TestLocalPutGetDelete(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()
	payload := []byte{0, 1, 2, 'p', 'd', 'f', 0xff}

	written, err := store.Put(ctx, "sources/abc/file.pdf", bytes.NewReader(payload))
	require.NoError(t, err)
	assert.Equal(t, int64(len(payload)), written)

	rc, err := store.Get(ctx, "sources/abc/file.pdf")
	require.NoError(t, err)
	defer func() { _ = rc.Close() }()
	got, err := io.ReadAll(rc)
	require.NoError(t, err)
	assert.Equal(t, payload, got)

	require.NoError(t, store.Delete(ctx, "sources/abc/file.pdf"))
	_, err = store.Get(ctx, "sources/abc/file.pdf")
	require.ErrorIs(t, err, ErrNotExist)

	// Delete is idempotent: cleanup paths may call it unconditionally.
	require.NoError(t, store.Delete(ctx, "sources/abc/file.pdf"))
}

func TestLocalPutOverwritesAndCreatesDirs(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	_, err := store.Put(ctx, "a/b/c.txt", bytes.NewReader([]byte("first")))
	require.NoError(t, err)
	_, err = store.Put(ctx, "a/b/c.txt", bytes.NewReader([]byte("second")))
	require.NoError(t, err)

	content, err := os.ReadFile(filepath.Join(root, "a", "b", "c.txt"))
	require.NoError(t, err)
	assert.Equal(t, "second", string(content))
}

func TestLocalGetMissing(t *testing.T) {
	store, _ := newTestStore(t)
	_, err := store.Get(context.Background(), "nope.txt")
	require.ErrorIs(t, err, ErrNotExist)
}

func TestLocalInvalidKeys(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	invalid := []string{
		"",
		"/etc/passwd",
		"../escape.txt",
		"a/../../escape.txt",
		"a/../..",
		"..",
		`..\escape.txt`,
		"a\\b.txt",
		".",
	}
	for _, key := range invalid {
		_, err := store.Put(ctx, key, bytes.NewReader([]byte("x")))
		assert.ErrorIs(t, err, ErrInvalidKey, "Put(%q)", key)

		_, err = store.Get(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidKey, "Get(%q)", key)

		err = store.Delete(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidKey, "Delete(%q)", key)
	}

	// Nothing escaped the root.
	_, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.txt"))
	require.True(t, os.IsNotExist(err))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestLocalNewLocalRequiresRoot(t *testing.T) {
	_, err := NewLocal("")
	require.Error(t, err)
}

func TestLocalExists(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	exists, err := store.Exists(ctx, "missing.txt")
	require.NoError(t, err)
	assert.False(t, exists)

	_, err = store.Put(ctx, "a/b.txt", bytes.NewReader([]byte("x")))
	require.NoError(t, err)
	exists, err = store.Exists(ctx, "a/b.txt")
	require.NoError(t, err)
	assert.True(t, exists)

	for _, key := range []string{"", "/etc/passwd", "..", "."} {
		_, err = store.Exists(ctx, key)
		assert.ErrorIs(t, err, ErrInvalidKey, "Exists(%q)", key)
	}
}

func TestLocalKeysSortedSkipsTmp(t *testing.T) {
	store, root := newTestStore(t)
	ctx := context.Background()

	for _, key := range []string{"b.txt", "a/c.txt", "a/b.txt"} {
		_, err := store.Put(ctx, key, bytes.NewReader([]byte("x")))
		require.NoError(t, err)
	}
	// Temp files from an interrupted Put must be skipped.
	require.NoError(t, os.WriteFile(filepath.Join(root, ".tmp-123456"), []byte("junk"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "a"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(root, "a", ".tmp-abcdef"), []byte("junk"), 0o600))

	keys, err := store.Keys(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"a/b.txt", "a/c.txt", "b.txt"}, keys)
}

func TestLocalCancelledContext(t *testing.T) {
	store, _ := newTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := store.Put(ctx, "a.txt", bytes.NewReader([]byte("x")))
	require.ErrorIs(t, err, context.Canceled)

	_, err = store.Get(ctx, "a.txt")
	require.ErrorIs(t, err, context.Canceled)

	err = store.Delete(ctx, "a.txt")
	require.ErrorIs(t, err, context.Canceled)

	_, err = store.Exists(ctx, "a.txt")
	require.ErrorIs(t, err, context.Canceled)

	_, err = store.Keys(ctx)
	require.ErrorIs(t, err, context.Canceled)
}
