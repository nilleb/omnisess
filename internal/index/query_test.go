package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

func seedMessages(t *testing.T, idx *sqliteIndex) {
	t.Helper()
	sess := &Session{
		ConversationID: "conv-msg", ProviderName: "pi", Tool: "pi",
		Project: "/tmp/proj", Branch: "main", Title: "Docker fixes",
		UpdatedAt: time.Unix(1_700_000_000, 0),
		Messages: []MessageRow{
			{Seq: 0, Role: "user", Timestamp: time.Unix(1_700_000_000, 0), Content: "why does docker compose fail?"},
			{Seq: 2, Role: "assistant", Content: "the volume path is relative"},
		},
	}
	if err := idx.EnsureSessionKey(CacheKey{Path: "pi:conv-msg", Mtime: 1}, "conv-msg", false, false, sess); err != nil {
		t.Fatalf("EnsureSessionKey: %v", err)
	}
}

func TestEnsureSessionKey_MessagesAndFTS(t *testing.T) {
	idx, _ := newTestIndex(t)
	seedMessages(t, idx)

	if n := countRows(t, idx.db, `SELECT COUNT(*) FROM messages WHERE conversation_id = 'conv-msg'`); n != 2 {
		t.Errorf("messages = %d, want 2", n)
	}
	if n := countRows(t, idx.db, `SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'compose'`); n != 1 {
		t.Errorf("fts hits = %d, want 1", n)
	}
	var tool, project, title, updated string
	if err := idx.db.QueryRow(`SELECT tool, project, title, updated_at FROM sessions WHERE id = 'conv-msg'`).
		Scan(&tool, &project, &title, &updated); err != nil {
		t.Fatal(err)
	}
	if tool != "pi" || project != "/tmp/proj" || title != "Docker fixes" || updated != "2023-11-14 22:13:20" {
		t.Errorf("sessions view = %q %q %q %q", tool, project, title, updated)
	}

	// A changed key rewrites; the FTS delete trigger must keep the mirror in sync.
	sess := &Session{ConversationID: "conv-msg", ProviderName: "pi",
		Messages: []MessageRow{{Seq: 0, Role: "user", Content: "kubernetes now"}}}
	if err := idx.EnsureSessionKey(CacheKey{Path: "pi:conv-msg", Mtime: 2}, "conv-msg", false, false, sess); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, idx.db, `SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'compose'`); n != 0 {
		t.Errorf("stale fts hits = %d, want 0", n)
	}
	if n := countRows(t, idx.db, `SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'kubernetes'`); n != 1 {
		t.Errorf("new fts hits = %d, want 1", n)
	}
}

func TestEnsureSessionKey_Validation(t *testing.T) {
	idx, _ := newTestIndex(t)
	if err := idx.EnsureSessionKey(CacheKey{}, "x", false, false, nil); err == nil {
		t.Error("expected nil-session error")
	}
}

func TestIsFresh(t *testing.T) {
	idx, _ := newTestIndex(t)
	key := CacheKey{Path: "pi:conv-msg", Mtime: 1}
	if fresh, err := idx.IsFresh("conv-msg", key, false); err != nil || fresh {
		t.Errorf("absent row: fresh=%v err=%v", fresh, err)
	}
	seedMessages(t, idx)
	cases := []struct {
		name string
		key  CacheKey
		full bool
		want bool
	}{
		{"same key", key, false, true},
		{"full requested, metadata stored", key, true, false},
		{"mtime changed", CacheKey{Path: key.Path, Mtime: 9}, false, false},
		{"size changed", CacheKey{Path: key.Path, Mtime: 1, Size: 5}, false, false},
	}
	for _, c := range cases {
		if fresh, err := idx.IsFresh("conv-msg", c.key, c.full); err != nil || fresh != c.want {
			t.Errorf("%s: fresh=%v err=%v, want %v", c.name, fresh, err, c.want)
		}
	}
}

func TestEnsureSession_DeleteMessagesError(t *testing.T) {
	idx, _ := newTestIndex(t)
	src := makeSourceFile(t, t.TempDir(), "s.jsonl", []byte("{}"))
	mustExec(t, idx.db, "DROP TABLE messages")
	if err := idx.EnsureSession(src, "dm", false, false, &Session{ConversationID: "dm", ProviderName: "x"}); err == nil {
		t.Error("expected DELETE messages error")
	}
}

func TestEnsureSession_InsertMessagesError(t *testing.T) {
	idx, _ := newTestIndex(t)
	src := makeSourceFile(t, t.TempDir(), "s.jsonl", []byte("{}"))
	mustExec(t, idx.db, `CREATE TRIGGER block_ins_msg BEFORE INSERT ON messages
		BEGIN SELECT RAISE(ABORT, 'insert msg blocked'); END`)
	sess := &Session{ConversationID: "im", ProviderName: "x", Messages: []MessageRow{{Role: "user", Content: "hi"}}}
	if err := idx.EnsureSession(src, "im", false, false, sess); err == nil {
		t.Error("expected INSERT messages error")
	}
}

func TestMigrate_V2FromV1(t *testing.T) {
	_, dbPath := newTestIndex(t)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Simulate a v1 database: v2's columns already present makes the
	// ALTER TABLE fail, which must surface and leave the DB unchanged.
	mustExec(t, db, "DELETE FROM schema_version WHERE version = 2")
	if err := migrate(db); err == nil || !strings.Contains(err.Error(), "schema v2") {
		t.Errorf("migrate: err = %v, want schema v2 error", err)
	}
	if n := countRows(t, db, "SELECT COUNT(*) FROM schema_version WHERE version = 2"); n != 0 {
		t.Errorf("version 2 recorded despite failure")
	}
}

func TestSessionFromModel_MessagesAndSyntheticIDs(t *testing.T) {
	in := &model.Session{
		ID: "s1", Tool: model.ToolOpenCode, Project: "/p", Branch: "b", Title: "t",
		Messages: []model.Message{
			{Role: model.RoleUser, Content: "hello"},
			{Role: model.RoleAssistant, ToolCalls: []model.ToolCall{{Name: "bash"}, {Name: "read", ID: "keep"}}},
		},
	}
	out := SessionFromModel(in, "opencode")
	if out.Tool != "opencode" || out.Project != "/p" || out.Branch != "b" || out.Title != "t" {
		t.Errorf("metadata not copied: %+v", out)
	}
	if len(out.Messages) != 1 || out.Messages[0].Seq != 0 || out.Messages[0].Content != "hello" {
		t.Errorf("messages = %+v, want only the non-empty one", out.Messages)
	}
	if out.ToolCalls[0].ToolCallID != "seq-1-0" || out.ToolCalls[1].ToolCallID != "keep" {
		t.Errorf("tool call ids = %q, %q", out.ToolCalls[0].ToolCallID, out.ToolCalls[1].ToolCallID)
	}
}

func TestQueryReadOnly(t *testing.T) {
	idx, dbPath := newTestIndex(t)
	seedMessages(t, idx)
	mustExec(t, idx.db, "PRAGMA wal_checkpoint(TRUNCATE)")

	cols, rows, err := QueryReadOnly(dbPath, `SELECT role, content, ts, CAST('blob' AS BLOB) AS b FROM messages ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cols, ",") != "role,content,ts,b" || len(rows) != 2 {
		t.Fatalf("cols=%v rows=%v", cols, rows)
	}
	if rows[0][1] != "why does docker compose fail?" || rows[0][3] != "blob" || rows[1][2] != nil {
		t.Errorf("rows = %v", rows)
	}

	_, _, err = QueryReadOnly(dbPath, SchemaQuery)
	if err != nil {
		t.Errorf("schema query: %v", err)
	}
	if _, _, err := QueryReadOnly(dbPath, "DELETE FROM messages"); err == nil {
		t.Error("expected write to be rejected")
	}
	if _, _, err := QueryReadOnly(dbPath, "SELEC nope"); err == nil {
		t.Error("expected syntax error")
	}
	// Fails while stepping to the second row, after Query succeeded.
	if _, _, err := QueryReadOnly(dbPath, "SELECT abs(x) FROM (SELECT 1 AS x UNION ALL SELECT -9223372036854775807 - 1)"); err == nil {
		t.Error("expected step error")
	}
}

func TestQueryReadOnly_MissingIndex(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope.sqlite")
	if _, _, err := QueryReadOnly(missing, "SELECT 1"); err == nil || !strings.Contains(err.Error(), "index --all") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("QueryReadOnly must not create the database")
	}
}
