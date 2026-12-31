// SPDX-License-Identifier: AGPL-3.0-only

package blobstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
)

// MigrationReport summarizes a MigrateLocalTo run.
type MigrationReport struct {
	Total     int
	Copied    int
	Skipped   int
	WouldCopy int
}

// MigrateLocalTo copies every blob from local to dst, verifying each
// copy by reading it back and comparing size and SHA-256. Keys already
// present in dst with identical contents are skipped, so a second run
// is a no-op. In dry-run mode nothing is written: missing or differing
// keys are counted in WouldCopy. A nil dst is only valid with dryRun
// (every key is would-copy). The run stops at the first error and
// returns the report accumulated so far.
func MigrateLocalTo(ctx context.Context, local *Local, dst BlobStore, dryRun bool, logf func(format string, args ...any)) (MigrationReport, error) {
	var report MigrationReport
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if !dryRun && dst == nil {
		return report, fmt.Errorf("blobstore: migrate: destination is required when not dry-run")
	}
	keys, err := local.Keys(ctx)
	if err != nil {
		return report, fmt.Errorf("blobstore: migrate: list local keys: %w", err)
	}
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		report.Total++
		data, err := readAllCloser(local, ctx, key)
		if err != nil {
			return report, fmt.Errorf("blobstore: migrate %q: read local: %w", key, err)
		}
		sum := sha256.Sum256(data)
		sumHex := hex.EncodeToString(sum[:])

		needsCopy := true
		if dst != nil {
			exists, err := dst.Exists(ctx, key)
			if err != nil {
				return report, fmt.Errorf("blobstore: migrate %q: check destination: %w", key, err)
			}
			if exists {
				dstData, err := readAllCloser(dst, ctx, key)
				if err != nil && !errors.Is(err, ErrNotExist) {
					return report, fmt.Errorf("blobstore: migrate %q: read destination: %w", key, err)
				}
				if err == nil {
					dstSum := sha256.Sum256(dstData)
					if len(dstData) == len(data) && dstSum == sum {
						report.Skipped++
						logf("skip %s (already present, sha256 verified)", key)
						needsCopy = false
					}
				}
			}
		}
		if !needsCopy {
			continue
		}
		if dryRun {
			report.WouldCopy++
			logf("would copy %s (%d bytes, sha256 %s)", key, len(data), sumHex)
			continue
		}
		// dst is non-nil here: the nil/non-dry-run case returned above.
		if _, err := dst.Put(ctx, key, bytes.NewReader(data)); err != nil {
			return report, fmt.Errorf("blobstore: migrate %q: copy to destination: %w", key, err)
		}
		verify, err := readAllCloser(dst, ctx, key)
		if err != nil {
			return report, fmt.Errorf("blobstore: migrate %q: verify copy: %w", key, err)
		}
		verifySum := sha256.Sum256(verify)
		if len(verify) != len(data) || verifySum != sum {
			return report, fmt.Errorf("blobstore: migrate %q: verification failed: size/sha256 mismatch after copy (local %d bytes sha256 %s, destination %d bytes sha256 %s)", key, len(data), sumHex, len(verify), hex.EncodeToString(verifySum[:]))
		}
		report.Copied++
		logf("copied %s (%d bytes, sha256 %s)", key, len(data), sumHex)
	}
	return report, nil
}

func readAllCloser(store BlobStore, ctx context.Context, key string) ([]byte, error) {
	rc, err := store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(rc)
}
