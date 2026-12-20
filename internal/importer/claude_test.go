package importer

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

func TestClaudeProjectDirName(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "absolute", path: "/Users/foo/bar", want: "-Users-foo-bar"},
		{name: "dots become dashes", path: "/Users/foo/dev/foo.bar", want: "-Users-foo-dev-foo-bar"},
		{name: "root", path: "/", want: "-"},
		{name: "empty", path: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClaudeProjectDirName(tt.path); got != tt.want {
				t.Errorf("ClaudeProjectDirName(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}

func readSessionLines(t *testing.T, path string) []map[string]interface{} {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []map[string]interface{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var m map[string]interface{}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid json line %q: %v", line, err)
		}
		out = append(out, m)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWriteClaudeSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	const sid = "11111111-2222-3333-4444-555555555555"
	project := "/tmp/omnisess-import-test"
	msgs := []ShareMessage{
		{
			Role:      model.RoleUser,
			Content:   "hello",
			Timestamp: time.Date(2026, 12, 19, 11, 45, 0, 0, time.UTC),
		},
		{
			Role:      model.RoleAssistant,
			Content:   "hi <there> & welcome",
			Timestamp: time.Date(2026, 12, 19, 11, 46, 0, 0, time.UTC),
		},
	}

	gotPath, err := WriteClaudeSession(project, sid, msgs, false)
	if err != nil {
		t.Fatalf("WriteClaudeSession error = %v", err)
	}
	wantPath := filepath.Join(home, ".claude", "projects", "-tmp-omnisess-import-test", sid+".jsonl")
	if gotPath != wantPath {
		t.Errorf("path = %q, want %q", gotPath, wantPath)
	}

	info, err := os.Stat(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("mode = %o, want 600", perm)
	}

	lines := readSessionLines(t, gotPath)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2", len(lines))
	}

	first := lines[0]
	if first["type"] != "user" || first["sessionId"] != sid || first["cwd"] != project {
		t.Errorf("unexpected first line metadata: %v", first)
	}
	if first["timestamp"] != "2026-12-19T11:45:00.000Z" {
		t.Errorf("timestamp = %v", first["timestamp"])
	}
	if first["parentUuid"] != nil {
		t.Errorf("parentUuid = %v, want nil", first["parentUuid"])
	}
	msg0, ok := first["message"].(map[string]interface{})
	if !ok {
		t.Fatalf("message not object: %v", first["message"])
	}
	if msg0["role"] != "user" || msg0["content"] != "hello" {
		t.Errorf("unexpected user message: %v", msg0)
	}

	second := lines[1]
	if second["type"] != "assistant" {
		t.Errorf("second type = %v", second["type"])
	}
	firstUUID, _ := first["uuid"].(string)
	if second["parentUuid"] != firstUUID {
		t.Errorf("second parentUuid = %v, want %q", second["parentUuid"], firstUUID)
	}
	msg1, _ := second["message"].(map[string]interface{})
	blocks, ok := msg1["content"].([]interface{})
	if !ok || len(blocks) != 1 {
		t.Fatalf("assistant content = %v, want 1 text block", msg1["content"])
	}
	block, _ := blocks[0].(map[string]interface{})
	if block["type"] != "text" || block["text"] != "hi <there> & welcome" {
		t.Errorf("unexpected assistant block: %v", block)
	}

	// Second write without force must fail.
	if _, err := WriteClaudeSession(project, sid, msgs, false); err == nil {
		t.Fatal("expected error overwriting without force")
	}
	// With force, it overwrites.
	if _, err := WriteClaudeSession(project, sid, msgs[:1], true); err != nil {
		t.Fatalf("force overwrite error = %v", err)
	}
	if lines := readSessionLines(t, gotPath); len(lines) != 1 {
		t.Errorf("after force overwrite got %d lines, want 1", len(lines))
	}
}

func TestWriteClaudeSession_EmptyMessages(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := WriteClaudeSession("/tmp/proj", "11111111-2222-3333-4444-555555555555", nil, false); err == nil {
		t.Fatal("expected error for empty messages")
	}
}

func TestIsUUID(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"11111111-2222-3333-4444-555555555555", true},
		{"D65EC0AF-FBDD-4B31-BBDD-0F89FD52255F", true},
		{"11111111-2222-3333-4444-55555555555", false},
		{"not-a-uuid", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := IsUUID(tt.in); got != tt.want {
			t.Errorf("IsUUID(%q) = %v, want %v", tt.in, got, tt.want)
		}
	}
}

func TestWriteClaudeSession_ErrorBranches(t *testing.T) {
	sid := "11111111-2222-3333-4444-555555555555"
	msgs := []ShareMessage{{
		Role:      model.RoleUser,
		Content:   "hi",
		Timestamp: time.Date(2026, 12, 19, 11, 45, 0, 0, time.UTC),
	}}

	boom := errors.New("boom")
	tests := []struct {
		name    string
		wantErr string
		setup   func(t *testing.T)
	}{
		{
			name:    "home dir error",
			wantErr: "resolve home dir",
			setup: func(t *testing.T) {
				t.Setenv("HOME", "")
			},
		},
		{
			name:    "stat path error",
			wantErr: "stat session path",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := statPath
				statPath = func(string) (os.FileInfo, error) { return nil, boom }
				t.Cleanup(func() { statPath = orig })
			},
		},
		{
			name:    "mkdir error",
			wantErr: "create claude project dir",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := mkdirAll
				mkdirAll = func(string, os.FileMode) error { return boom }
				t.Cleanup(func() { mkdirAll = orig })
			},
		},
		{
			name:    "create temp error",
			wantErr: "create temp session file",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := createTemp
				createTemp = func(string, string) (*os.File, error) { return nil, boom }
				t.Cleanup(func() { createTemp = orig })
			},
		},
		{
			name:    "uuid error",
			wantErr: "generate message uuid",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := randRead
				randRead = func([]byte) (int, error) { return 0, boom }
				t.Cleanup(func() { randRead = orig })
			},
		},
		{
			name:    "encode error",
			wantErr: "encode session line",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := jsonEncode
				jsonEncode = func(*json.Encoder, interface{}) error { return boom }
				t.Cleanup(func() { jsonEncode = orig })
			},
		},
		{
			name:    "flush error",
			wantErr: "flush session file",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := flushWriter
				flushWriter = func(*bufio.Writer) error { return boom }
				t.Cleanup(func() { flushWriter = orig })
			},
		},
		{
			name:    "chmod error",
			wantErr: "chmod session file",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := chmodFile
				chmodFile = func(*os.File, os.FileMode) error { return boom }
				t.Cleanup(func() { chmodFile = orig })
			},
		},
		{
			name:    "close error",
			wantErr: "close session file",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := closeFile
				closeFile = func(*os.File) error { return boom }
				t.Cleanup(func() { closeFile = orig })
			},
		},
		{
			name:    "rename error",
			wantErr: "write session file",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				orig := renameFile
				renameFile = func(string, string) error { return boom }
				t.Cleanup(func() { renameFile = orig })
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setup(t)
			_, err := WriteClaudeSession("/tmp/proj", sid, msgs, false)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want substring %q", err, tt.wantErr)
			}
		})
	}
}
