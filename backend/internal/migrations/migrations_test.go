// SPDX-License-Identifier: AGPL-3.0-only

package migrations

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedMigrationFiles(t *testing.T) {
	entries, err := FS.ReadDir(".")
	require.NoError(t, err)

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}

	assert.ElementsMatch(t, []string{
		"0001_extensions_users_sessions.sql",
		"0002_groups_notebooks_providers.sql",
		"0003_sources_chunks.sql",
		"0004_chats_messages_notes_highlights.sql",
		"0005_outputs_events.sql",
		"0006_indexes.sql",
		"0007_provider_connections_v2.sql",
		"0008_provider_oauth_states.sql",
		"0009_sources_ingestion.sql",
		"0010_chunk_embeddings.sql",
		"0011_source_summary_model.sql",
		"0012_outputs_generation.sql",
		"0013_sources_document_type.sql",
		"0014_recovery_codes.sql",
		"0015_voice_capture.sql",
		"0016_study_generation.sql",
		"0017_capture.sql",
	}, names)
}
