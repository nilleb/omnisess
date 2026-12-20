package index

import (
	"database/sql"
	"fmt"
)

// schemaSQL is the embedded DDL applied by migrate(). All columns use OTel
// GenAI naming where applicable; file-I/O columns use the omnisess.file.*
// namespace. Multi-statement script; migrate() exec's it once.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS schema_version (
    version INTEGER PRIMARY KEY
);

INSERT OR IGNORE INTO schema_version (version) VALUES (1);

CREATE TABLE IF NOT EXISTS session_metadata (
    conversation_id            TEXT PRIMARY KEY,
    provider_name              TEXT NOT NULL,
    request_model              TEXT,
    response_model             TEXT,
    started_at                 INTEGER,
    updated_at                 INTEGER,
    total_input_tokens         INTEGER NOT NULL DEFAULT 0,
    total_output_tokens        INTEGER NOT NULL DEFAULT 0,
    total_cache_create_tokens  INTEGER NOT NULL DEFAULT 0,
    total_cache_read_tokens    INTEGER NOT NULL DEFAULT 0,
    tool_call_count            INTEGER NOT NULL DEFAULT 0,
    error_count                INTEGER NOT NULL DEFAULT 0,
    source_file_path           TEXT NOT NULL,
    source_file_mtime          INTEGER NOT NULL,
    source_file_size           INTEGER NOT NULL,
    has_full_payloads          INTEGER NOT NULL DEFAULT 0,
    indexed_at                 INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_session_updated ON session_metadata(updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_session_provider ON session_metadata(provider_name);

CREATE TABLE IF NOT EXISTS tool_calls (
    conversation_id   TEXT NOT NULL,
    tool_call_id      TEXT NOT NULL,
    tool_name         TEXT NOT NULL,
    tool_type         TEXT,
    operation_name    TEXT NOT NULL DEFAULT 'execute_tool',
    provider_name     TEXT NOT NULL,
    is_error          INTEGER NOT NULL DEFAULT 0,
    ts                INTEGER NOT NULL,
    file_path         TEXT,
    file_op           TEXT,
    file_lines_added  INTEGER,
    file_lines_removed INTEGER,
    file_content_size INTEGER,
    arguments_json    TEXT,
    result_json       TEXT,
    PRIMARY KEY (conversation_id, tool_call_id),
    FOREIGN KEY (conversation_id) REFERENCES session_metadata(conversation_id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_tool_calls_conv ON tool_calls(conversation_id);
CREATE INDEX IF NOT EXISTS idx_tool_calls_name ON tool_calls(tool_name);
CREATE INDEX IF NOT EXISTS idx_tool_calls_file ON tool_calls(file_path) WHERE file_path IS NOT NULL;
`

// schemaV2SQL makes the index queryable as a session log: it adds the
// tool/project/branch/title columns, a messages table with an FTS5 mirror
// (kept in sync by triggers) and a human-friendly `sessions` view.
//
// The index is a derived cache, so v2 drops every v1 row: v1 rows carry no
// messages and an unchanged cache key would otherwise skip them forever.
// The script runs in its own transaction so a failure leaves v1 intact.
const schemaV2SQL = `
BEGIN;
DELETE FROM tool_calls;
DELETE FROM session_metadata;
ALTER TABLE session_metadata ADD COLUMN tool TEXT;
ALTER TABLE session_metadata ADD COLUMN project TEXT;
ALTER TABLE session_metadata ADD COLUMN branch TEXT;
ALTER TABLE session_metadata ADD COLUMN title TEXT;
CREATE INDEX IF NOT EXISTS idx_session_tool ON session_metadata(tool);

CREATE TABLE IF NOT EXISTS messages (
    conversation_id TEXT NOT NULL,
    seq             INTEGER NOT NULL,
    role            TEXT NOT NULL,
    ts              INTEGER,
    content         TEXT NOT NULL,
    PRIMARY KEY (conversation_id, seq),
    FOREIGN KEY (conversation_id) REFERENCES session_metadata(conversation_id) ON DELETE CASCADE
);

CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
    content, content='messages', tokenize='unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS messages_ai AFTER INSERT ON messages BEGIN
    INSERT INTO messages_fts(rowid, content) VALUES (new.rowid, new.content);
END;

CREATE TRIGGER IF NOT EXISTS messages_ad AFTER DELETE ON messages BEGIN
    INSERT INTO messages_fts(messages_fts, rowid, content) VALUES ('delete', old.rowid, old.content);
END;

CREATE VIEW IF NOT EXISTS sessions AS
SELECT conversation_id                    AS id,
       tool,
       project,
       branch,
       title,
       request_model                      AS model,
       datetime(started_at, 'unixepoch')  AS started_at,
       datetime(updated_at, 'unixepoch')  AS updated_at,
       tool_call_count,
       error_count
  FROM session_metadata;

INSERT INTO schema_version (version) VALUES (2);
COMMIT;
`

// migrate applies the schema. Safe to call multiple times — IF NOT EXISTS
// guards every v1 statement and INSERT OR IGNORE makes the version-row write
// idempotent; v2 runs only when schema_version says it has not run yet.
func migrate(db *sql.DB) error {
	if _, err := db.Exec(schemaSQL); err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}
	var version int
	err := db.QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&version)
	if err == nil && version < 2 {
		_, err = db.Exec(schemaV2SQL)
	}
	if err != nil {
		_, _ = db.Exec(`ROLLBACK`)
		return fmt.Errorf("apply schema v2: %w", err)
	}
	return nil
}
