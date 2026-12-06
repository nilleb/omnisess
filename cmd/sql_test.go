package cmd

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/psacc/omnisess/internal/model"
	"github.com/psacc/omnisess/internal/source"
)

// memSrc is a non-Claude source serving one in-memory session whose Get
// leaves Tool empty, exercising the indexer's Tool fallback.
type memSrc struct{ calls int }

func (m *memSrc) Name() model.Tool { return model.ToolPi }
func (m *memSrc) List(_ source.ListOptions) ([]model.Session, error) {
	return []model.Session{{ID: "mem-1", Tool: model.ToolPi, UpdatedAt: time.Unix(1_700_000_000, 0)}}, nil
}
func (m *memSrc) Get(_ string) (*model.Session, error) {
	m.calls++
	return &model.Session{ID: "mem-1", Title: "multi\nline", Messages: []model.Message{
		{Role: model.RoleUser, Content: "how do I rotate the qdrant key?"},
	}}, nil
}
func (m *memSrc) Search(_ string, _ source.ListOptions) ([]model.SearchResult, error) {
	return nil, nil
}

func resetSQLFlags() { flagSQLSchema = false }

// seedSQLIndex indexes memSrc into a temp index and returns the source.
func seedSQLIndex(t *testing.T) *memSrc {
	t.Helper()
	withTempIndex(t)
	resetFlags()
	resetSQLFlags()
	idx, err := openDefaultIndex()
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	src := &memSrc{}
	var buf strings.Builder
	if n := indexSourceTo(&buf, src, idx, false, false); n != 1 {
		t.Fatalf("indexed %d, want 1: %s", n, buf.String())
	}
	// Second pass is a cache hit: no Get.
	if n := indexSourceTo(&buf, src, idx, false, false); n != 1 || src.calls != 1 {
		t.Fatalf("second pass indexed %d with %d Get calls", n, src.calls)
	}
	return src
}

func TestRunSQL_Table(t *testing.T) {
	seedSQLIndex(t)
	var out strings.Builder
	err := runSQLTo(&out, strings.NewReader(""), []string{"SELECT tool, title, branch, (SELECT count(*) FROM messages_fts WHERE messages_fts MATCH 'qdrant') hits FROM sessions"})
	if err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"tool", "pi", "multi ⏎ line", "NULL", "1"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestRunSQL_JSONFromStdin(t *testing.T) {
	seedSQLIndex(t)
	flagJSON = true
	t.Cleanup(resetFlags)
	var out strings.Builder
	if err := runSQLTo(&out, strings.NewReader("SELECT provider_name AS p FROM session_metadata"), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"p": "pi"`) {
		t.Errorf("json = %s", out.String())
	}
}

func TestRunSQL_Schema(t *testing.T) {
	seedSQLIndex(t)
	flagSQLSchema = true
	t.Cleanup(resetSQLFlags)
	var out strings.Builder
	if err := runSQLTo(&out, strings.NewReader(""), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "CREATE VIEW sessions") || strings.Contains(out.String(), "messages_fts_data") {
		t.Errorf("schema = %s", out.String())
	}
}

func TestRunSQL_Errors(t *testing.T) {
	seedSQLIndex(t)
	var out strings.Builder
	if err := runSQLTo(&out, strings.NewReader("  \n"), nil); err == nil {
		t.Error("expected empty-query error")
	}
	if err := runSQLTo(&out, iotest.ErrReader(errors.New("boom")), nil); err == nil {
		t.Error("expected stdin read error")
	}
	if err := runSQLTo(&out, nil, []string{"DELETE FROM messages"}); err == nil {
		t.Error("expected read-only rejection")
	}
}

func TestRunSQL_PathError(t *testing.T) {
	resetSQLFlags()
	t.Setenv("OMNISESS_INDEX_PATH", "")
	t.Setenv("HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if err := runSQLTo(&strings.Builder{}, nil, []string{"SELECT 1"}); err == nil {
		t.Error("expected DefaultPath error")
	}
}

func TestRunSQL_CobraAdapter(t *testing.T) {
	resetSQLFlags()
	withTempIndex(t) // file does not exist yet → "run index" error
	silenceOutput(t)
	if err := runSQL(newNoopCmd(), []string{"SELECT 1"}); err == nil || !strings.Contains(err.Error(), "index --all") {
		t.Errorf("err = %v", err)
	}
}

func TestIndexOneSession_NonClaudeWriteError(t *testing.T) {
	withTempIndex(t)
	idx, err := openDefaultIndex()
	if err != nil {
		t.Fatal(err)
	}
	_ = idx.Close()
	var buf strings.Builder
	if indexOneSession(&buf, &memSrc{}, idx, model.Session{ID: "mem-1", Tool: model.ToolPi}, false, false) {
		t.Error("expected false on closed index")
	}
	if !strings.Contains(buf.String(), "warning: index pi:mem-1") {
		t.Errorf("warning = %q", buf.String())
	}
}

func TestProviderName(t *testing.T) {
	for tool, want := range map[model.Tool]string{
		model.ToolClaude: "anthropic", model.ToolCodex: "openai", model.ToolOpenCode: "opencode",
	} {
		if got := providerName(tool); got != want {
			t.Errorf("providerName(%s) = %q, want %q", tool, got, want)
		}
	}
}
