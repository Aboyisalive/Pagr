// SPDX-License-Identifier: AGPL-3.0-only

package db_test

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
)

// TestIntegrationPaginationPagesPartitionRows proves every *Page query
// pages in SQL with a stable id tiebreaker: with all sort timestamps
// forced equal, consecutive pages partition the visible rows exactly
// (no repeats, no skips, id order in the sort direction), and the
// notebook page resolves role + view filter before LIMIT.
func TestIntegrationPaginationPagesPartitionRows(t *testing.T) {
	dsn := testDatabaseURL(t)
	lockIntegrationDB(t, dsn)
	ctx := context.Background()

	sqlDB, err := migrations.OpenDB(dsn)
	require.NoError(t, err)
	defer func() { _ = sqlDB.Close() }()
	require.Eventually(t, func() bool { return sqlDB.PingContext(ctx) == nil },
		60*time.Second, 500*time.Millisecond, "database should become pingable")
	resetSchema(t, sqlDB)
	require.NoError(t, migrations.Up(ctx, sqlDB))
	pool := newPool(t, dsn)
	defer pool.Close()
	q := db.New(pool)

	alice, err := q.CreateUser(ctx, db.CreateUserParams{
		Email: "page-alice@example.com", PasswordHash: "hash",
		DisplayName: "Alice", UiLanguage: "en",
	})
	require.NoError(t, err)
	bob, err := q.CreateUser(ctx, db.CreateUserParams{
		Email: "page-bob@example.com", PasswordHash: "hash",
		DisplayName: "Bob", UiLanguage: "en",
	})
	require.NoError(t, err)

	const n = 5
	var notebooks []db.Notebook
	for i := range n {
		nb, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
			OwnerID: alice.ID, Title: fmt.Sprintf("nb-%d", i),
			OutputLanguage: "en", AccessMode: "invite_only",
		})
		require.NoError(t, err)
		_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
			NotebookID: nb.ID, UserID: alice.ID, Role: "owner", AddedBy: alice.ID,
		})
		require.NoError(t, err)
		notebooks = append(notebooks, nb)
	}
	// One notebook shared with alice as recipient, one private to bob.
	shared, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: bob.ID, Title: "shared", OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: shared.ID, UserID: bob.ID, Role: "owner", AddedBy: bob.ID,
	})
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: shared.ID, UserID: alice.ID, Role: "recipient", AddedBy: bob.ID,
	})
	require.NoError(t, err)
	private, err := q.CreateNotebook(ctx, db.CreateNotebookParams{
		OwnerID: bob.ID, Title: "private", OutputLanguage: "en", AccessMode: "invite_only",
	})
	require.NoError(t, err)
	_, err = q.CreateNotebookAccess(ctx, db.CreateNotebookAccessParams{
		NotebookID: private.ID, UserID: bob.ID, Role: "owner", AddedBy: bob.ID,
	})
	require.NoError(t, err)

	nb := notebooks[0]
	var sources []db.Source
	var chats []db.Chat
	for i := range n {
		src, err := q.CreateSource(ctx, db.CreateSourceParams{
			NotebookID: nb.ID, Type: "text", Title: fmt.Sprintf("src-%d", i),
			Status: "ready", KeyTopics: []byte(`[]`),
		})
		require.NoError(t, err)
		sources = append(sources, src)

		chat, err := q.CreateChat(ctx, db.CreateChatParams{
			NotebookID: nb.ID, UserID: alice.ID, Title: fmt.Sprintf("chat-%d", i),
		})
		require.NoError(t, err)
		chats = append(chats, chat)

		_, err = q.CreateNote(ctx, db.CreateNoteParams{
			NotebookID: nb.ID, AuthorID: alice.ID, Title: fmt.Sprintf("note-%d", i),
			Content: []byte(`{"type":"doc"}`), PlainText: "x",
		})
		require.NoError(t, err)

		_, err = q.CreateOutput(ctx, db.CreateOutputParams{
			NotebookID: nb.ID, CreatedBy: alice.ID, Kind: "summary",
			Title: fmt.Sprintf("out-%d", i), Language: "en",
			Payload: []byte(`{"body":"x"}`), SourceIds: []pgtype.UUID{},
			Version: 1, Status: "ready",
		})
		require.NoError(t, err)

		_, err = q.CreateHighlight(ctx, db.CreateHighlightParams{
			SourceID: sources[0].ID, UserID: alice.ID, Color: "yellow",
			Anchor: []byte(`{"quote":"x"}`),
		})
		require.NoError(t, err)

		_, err = q.CreateMessage(ctx, db.CreateMessageParams{
			ChatID: chats[0].ID, Role: "user", Content: fmt.Sprintf("m-%d", i),
			Citations: []byte(`[]`),
		})
		require.NoError(t, err)

		_, err = q.CreateProviderConnection(ctx, db.CreateProviderConnectionParams{
			UserID: alice.ID, Kind: "api_key", Adapter: "openai_chat",
			CredentialEnc: []byte("enc"), Nonce: []byte("nonce-123456789012"),
			KeyID: "v1", Label: fmt.Sprintf("conn-%d", i), Meta: []byte(`{}`), Status: "active",
		})
		require.NoError(t, err)
	}
	// Foreign rows that must never appear in alice's pages.
	_, err = q.CreateChat(ctx, db.CreateChatParams{NotebookID: nb.ID, UserID: bob.ID, Title: "bob chat"})
	require.NoError(t, err)
	_, err = q.CreateHighlight(ctx, db.CreateHighlightParams{
		SourceID: sources[0].ID, UserID: bob.ID, Color: "pink", Anchor: []byte(`{"quote":"y"}`),
	})
	require.NoError(t, err)

	// Force exact sort-key ties everywhere; only the id tiebreaker can
	// order pages now.
	for _, table := range []string{
		"notebooks", "sources", "chats", "notes",
		"highlights", "outputs", "provider_connections",
	} {
		_, err := pool.Exec(ctx,
			"UPDATE "+table+" SET created_at = '2026-01-01T00:00:00Z', updated_at = '2026-01-01T00:00:00Z'")
		require.NoError(t, err, table)
	}
	// messages has no updated_at column.
	_, err = pool.Exec(ctx,
		"UPDATE messages SET created_at = '2026-01-01T00:00:00Z'")
	require.NoError(t, err)

	// collect pages of 2 until a short page, returning ids in order.
	collect := func(fetch func(limit, offset int32) []pgtype.UUID) []pgtype.UUID {
		var all []pgtype.UUID
		for offset := int32(0); ; offset += 2 {
			page := fetch(2, offset)
			all = append(all, page...)
			if len(page) < 2 {
				return all
			}
			require.Less(t, len(all), 50, "paging must terminate")
		}
	}
	assertPartition := func(name string, got []pgtype.UUID, wantCount int, descending bool) {
		t.Helper()
		require.Len(t, got, wantCount, name)
		seen := map[string]bool{}
		for _, id := range got {
			assert.False(t, seen[id.String()], "%s: id %s repeated across pages", name, id)
			seen[id.String()] = true
		}
		sorted := append([]pgtype.UUID(nil), got...)
		sort.Slice(sorted, func(i, j int) bool {
			c := bytes.Compare(sorted[i].Bytes[:], sorted[j].Bytes[:])
			if descending {
				return c > 0
			}
			return c < 0
		})
		assert.Equal(t, sorted, got, "%s: tied timestamps must page in id order", name)
	}

	// Notebooks: 5 owned + 1 recipient-shared, private excluded, roles
	// resolved in the same query.
	var roles []string
	nbIDs := collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListNotebooksForUserPage(ctx, db.ListNotebooksForUserPageParams{
			UserID: alice.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		ids := make([]pgtype.UUID, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
			roles = append(roles, row.Role)
			assert.NotEqual(t, private.ID, row.ID)
		}
		return ids
	})
	assertPartition("notebooks", nbIDs, n+1, true)
	assert.ElementsMatch(t,
		[]string{"owner", "owner", "owner", "owner", "owner", "recipient"}, roles)

	assertPartition("sources", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListSourcesByNotebookPage(ctx, db.ListSourcesByNotebookPageParams{
			NotebookID: nb.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.Source) pgtype.UUID { return r.ID })
	}), n, false)

	assertPartition("chats", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListChatsByNotebookAndUserPage(ctx, db.ListChatsByNotebookAndUserPageParams{
			NotebookID: nb.ID, UserID: alice.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.Chat) pgtype.UUID { return r.ID })
	}), n, false)

	assertPartition("messages", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListMessagesByChatPage(ctx, db.ListMessagesByChatPageParams{
			ChatID: chats[0].ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.Message) pgtype.UUID { return r.ID })
	}), n, false)

	assertPartition("notes", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListNotesByNotebookPage(ctx, db.ListNotesByNotebookPageParams{
			NotebookID: nb.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.Note) pgtype.UUID { return r.ID })
	}), n, true)

	assertPartition("outputs", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListOutputsByNotebookPage(ctx, db.ListOutputsByNotebookPageParams{
			NotebookID: nb.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		for _, row := range rows {
			assert.JSONEq(t, `{"body":"x"}`, string(row.Payload),
				"list page keeps payload whole for the Studio panel")
		}
		return idsOf(rows, func(r db.Output) pgtype.UUID { return r.ID })
	}), n, true)

	assertPartition("highlights by source", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListHighlightsBySourceForUserPage(ctx, db.ListHighlightsBySourceForUserPageParams{
			SourceID: sources[0].ID, UserID: alice.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.Highlight) pgtype.UUID { return r.ID })
	}), n, false)

	assertPartition("highlights by notebook", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListHighlightsByNotebookForUserPage(ctx, db.ListHighlightsByNotebookForUserPageParams{
			NotebookID: nb.ID, UserID: alice.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		for _, row := range rows {
			assert.Equal(t, sources[0].Title, row.SourceTitle)
		}
		return idsOf(rows, func(r db.ListHighlightsByNotebookForUserPageRow) pgtype.UUID { return r.ID })
	}), n, true)

	assertPartition("connections", collect(func(limit, offset int32) []pgtype.UUID {
		rows, err := q.ListProviderConnectionsByUserPage(ctx, db.ListProviderConnectionsByUserPageParams{
			UserID: alice.ID, Limit: limit, Offset: offset,
		})
		require.NoError(t, err)
		return idsOf(rows, func(r db.ProviderConnection) pgtype.UUID { return r.ID })
	}), n, false)

	// A clamped huge offset is an empty page, not a SQL error.
	rows, err := q.ListNotebooksForUserPage(ctx, db.ListNotebooksForUserPageParams{
		UserID: alice.ID, Limit: 200, Offset: 1<<31 - 1,
	})
	require.NoError(t, err)
	assert.Empty(t, rows)

	pool.Close()
	resetSchema(t, sqlDB)
}

func idsOf[T any](rows []T, id func(T) pgtype.UUID) []pgtype.UUID {
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, id(row))
	}
	return ids
}
