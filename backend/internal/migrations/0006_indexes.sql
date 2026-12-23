-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Secondary indexes beyond the chunks indexes created in 0003. Includes the
-- indexes named in build plan section 4: notebook_access (user_id),
-- sources (notebook_id), messages (chat_id, created_at).
CREATE INDEX notebook_access_user_idx ON notebook_access (user_id);
CREATE INDEX sources_notebook_idx ON sources (notebook_id);
CREATE INDEX messages_chat_created_idx ON messages (chat_id, created_at);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);
CREATE INDEX groups_owner_idx ON groups (owner_id);
CREATE INDEX group_members_user_idx ON group_members (user_id);
CREATE INDEX notebooks_owner_idx ON notebooks (owner_id);
CREATE INDEX provider_connections_user_idx ON provider_connections (user_id);
CREATE INDEX notes_notebook_idx ON notes (notebook_id);
CREATE INDEX notes_author_idx ON notes (author_id);
CREATE INDEX highlights_source_user_idx ON highlights (source_id, user_id);
CREATE INDEX highlights_user_idx ON highlights (user_id);
CREATE INDEX chats_notebook_idx ON chats (notebook_id);
CREATE INDEX chats_user_idx ON chats (user_id);
CREATE INDEX outputs_notebook_created_idx ON outputs (notebook_id, created_at);
CREATE INDEX events_user_created_idx ON events (user_id, created_at);
CREATE INDEX events_notebook_idx ON events (notebook_id);
CREATE INDEX events_type_idx ON events (type);

-- +goose Down
DROP INDEX IF EXISTS events_type_idx;
DROP INDEX IF EXISTS events_notebook_idx;
DROP INDEX IF EXISTS events_user_created_idx;
DROP INDEX IF EXISTS outputs_notebook_created_idx;
DROP INDEX IF EXISTS chats_user_idx;
DROP INDEX IF EXISTS chats_notebook_idx;
DROP INDEX IF EXISTS highlights_user_idx;
DROP INDEX IF EXISTS highlights_source_user_idx;
DROP INDEX IF EXISTS notes_author_idx;
DROP INDEX IF EXISTS notes_notebook_idx;
DROP INDEX IF EXISTS provider_connections_user_idx;
DROP INDEX IF EXISTS notebooks_owner_idx;
DROP INDEX IF EXISTS group_members_user_idx;
DROP INDEX IF EXISTS groups_owner_idx;
DROP INDEX IF EXISTS sessions_expires_idx;
DROP INDEX IF EXISTS sessions_user_idx;
DROP INDEX IF EXISTS messages_chat_created_idx;
DROP INDEX IF EXISTS sources_notebook_idx;
DROP INDEX IF EXISTS notebook_access_user_idx;
