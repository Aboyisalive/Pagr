// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// memStore is an in-memory BlobStore used as a migration destination.
type memStore struct {
	data map[string][]byte
}

func newMemStore() *memStore { return &memStore{data: map[string][]byte{}} }

func (m *memStore) Put(_ context.Context, key string, r io.Reader) (int64, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return 0, err
	}
	m.data[key] = data
	return int64(len(data)), nil
}

func (m *memStore) Get(_ context.Context, key string) (io.ReadCloser, error) {
	data, ok := m.data[key]
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrNotExist, key)
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (m *memStore) Delete(_ context.Context, key string) error {
	delete(m.data, key)
	return nil
}

func (m *memStore) Exists(_ context.Context, key string) (bool, error) {
	_, ok := m.data[key]
	return ok, nil
}

func seedLocal(t *testing.T) (*Local, map[string]string) {
	t.Helper()
	store, _ := newTestStore(t)
	files := map[string]string{
		"sources/abc/file.pdf": "pdf-bytes",
		"sources/def/text.txt": "hello world",
		"a/b/c.bin":            "\x00\x01\x02binary",
	}
	for key, content := range files {
		_, err := store.Put(context.Background(), key, strings.NewReader(content))
		require.NoError(t, err)
	}
	return store, files
}

func collectLogs() (*[]string, func(string, ...any)) {
	var lines []string
	return &lines, func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}
}

func TestMigrateDryRunCopiesNothing(t *testing.T) {
	local, files := seedLocal(t)
	dst := newMemStore()
	logs, logf := collectLogs()

	report, err := MigrateLocalTo(context.Background(), local, dst, true, logf)
	require.NoError(t, err)
	assert.Equal(t, len(files), report.Total)
	assert.Equal(t, len(files), report.WouldCopy)
	assert.Equal(t, 0, report.Copied)
	assert.Equal(t, 0, report.Skipped)
	assert.Empty(t, dst.data, "dry run must write nothing")
	for _, line := range *logs {
		assert.Contains(t, line, "would copy")
	}
	assert.Len(t, *logs, len(files))
}

func TestMigrateDryRunNilDst(t *testing.T) {
	local, files := seedLocal(t)
	_, logf := collectLogs()

	report, err := MigrateLocalTo(context.Background(), local, nil, true, logf)
	require.NoError(t, err)
	assert.Equal(t, len(files), report.Total)
	assert.Equal(t, len(files), report.WouldCopy)
}

func TestMigrateNilDstRealRunErrors(t *testing.T) {
	local, _ := seedLocal(t)
	_, logf := collectLogs()

	_, err := MigrateLocalTo(context.Background(), local, nil, false, logf)
	require.Error(t, err)
}

func TestMigrateRealRunCopiesAndVerifies(t *testing.T) {
	local, files := seedLocal(t)
	dst := newMemStore()
	logs, logf := collectLogs()

	report, err := MigrateLocalTo(context.Background(), local, dst, false, logf)
	require.NoError(t, err)
	assert.Equal(t, len(files), report.Total)
	assert.Equal(t, len(files), report.Copied)
	assert.Equal(t, 0, report.Skipped)
	assert.Equal(t, 0, report.WouldCopy)
	for key, content := range files {
		assert.Equal(t, content, string(dst.data[key]), "key %s", key)
	}
	for _, line := range *logs {
		assert.Contains(t, line, "copied")
	}

	// Second run is idempotent: everything is skipped, sha256 verified.
	*logs = nil
	report, err = MigrateLocalTo(context.Background(), local, dst, false, logf)
	require.NoError(t, err)
	assert.Equal(t, 0, report.Copied)
	assert.Equal(t, len(files), report.Skipped)
	for _, line := range *logs {
		assert.Contains(t, line, "skip ")
		assert.Contains(t, line, "(already present, sha256 verified)")
	}
}

func TestMigrateOverwritesDifferentContent(t *testing.T) {
	local, files := seedLocal(t)
	dst := newMemStore()
	// One key identical, one different, one missing.
	dst.data["sources/abc/file.pdf"] = []byte(files["sources/abc/file.pdf"])
	dst.data["sources/def/text.txt"] = []byte("stale content")
	_, logf := collectLogs()

	report, err := MigrateLocalTo(context.Background(), local, dst, false, logf)
	require.NoError(t, err)
	assert.Equal(t, 1, report.Skipped)
	assert.Equal(t, 2, report.Copied)
	for key, content := range files {
		assert.Equal(t, content, string(dst.data[key]), "key %s", key)
	}
}
