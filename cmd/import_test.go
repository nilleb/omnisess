package cmd

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/psacc/omnisess/internal/model"
	"github.com/psacc/omnisess/internal/source"
)

func TestRunImport_File(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	md := "URL Source: https://claude.ai/share/11111111-2222-3333-4444-555555555555\n\n" +
		"Markdown Content:\n" +
		"### alice said: hello there\n\nhello there\n\n" +
		"### Claude responded: general kenobi\n\ngeneral kenobi\n\n" +
		"Dec 19, 11:45 AM\n"
	mdPath := filepath.Join(t.TempDir(), "share.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()

	restore := saveImportFlags()
	t.Cleanup(restore)
	flagJSON = false
	importDir = project
	importSessionID = ""
	importForce = false
	importDryRun = false

	if err := runImport(importCmd, []string{mdPath}); err != nil {
		t.Fatalf("runImport error = %v", err)
	}

	const sid = "11111111-2222-3333-4444-555555555555"

	srcs := source.ByName(model.ToolClaude)
	if len(srcs) == 0 {
		t.Fatal("claude source not registered")
	}
	sess, err := srcs[0].Get(sid)
	if err != nil {
		t.Fatalf("claude Get error = %v", err)
	}
	if sess == nil {
		t.Fatal("imported session not visible to claude source")
	}
	if len(sess.Messages) != 2 {
		t.Errorf("got %d messages, want 2", len(sess.Messages))
	}
	if sess.Messages[0].Content != "hello there" {
		t.Errorf("first message = %q", sess.Messages[0].Content)
	}
}

func TestRunImport_DryRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	md := "URL Source: https://claude.ai/share/22222222-3333-4444-5555-666666666666\n\n" +
		"Markdown Content:\n### alice said: hi\n\nhi\n\n### Claude responded: yo\n\nyo\n\n1:00 PM\n"
	mdPath := filepath.Join(t.TempDir(), "share.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}

	restore := saveImportFlags()
	t.Cleanup(restore)
	flagJSON = false
	importDir = t.TempDir()
	importSessionID = ""
	importForce = false
	importDryRun = true

	if err := runImport(importCmd, []string{mdPath}); err != nil {
		t.Fatalf("runImport error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("dry run created ~/.claude: stat err = %v", err)
	}
}

func TestRunImport_InvalidInput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	restore := saveImportFlags()
	t.Cleanup(restore)
	flagJSON = false
	importDir = t.TempDir()
	importDryRun = false

	if err := runImport(importCmd, []string{filepath.Join(t.TempDir(), "missing.md")}); err == nil {
		t.Fatal("expected error for missing file")
	}
	if err := runImport(importCmd, []string{"https://example.com/not-share"}); err == nil {
		t.Fatal("expected error for invalid URL")
	}
}

func saveImportFlags() func() {
	dir, sessionID, force, dryRun, jsonFlag := importDir, importSessionID, importForce, importDryRun, flagJSON
	return func() {
		importDir, importSessionID, importForce, importDryRun, flagJSON = dir, sessionID, force, dryRun, jsonFlag
	}
}

func TestRunImport_WarningsAndJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	md := "URL Source: https://claude.ai/share/33333333-4444-5555-6666-777777777777\n\n" +
		"Markdown Content:\n" +
		"### alice said: hi\n\nhi\n\n" +
		"### Claude responded\n\nThis response didn't load.\n\n1:00 PM\n\n" +
		"### Claude responded: hello\n\nhello\n\n1:01 PM\n"
	mdPath := filepath.Join(t.TempDir(), "share.md")
	if err := os.WriteFile(mdPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}

	restore := saveImportFlags()
	t.Cleanup(restore)
	flagJSON = true
	importDir = t.TempDir()
	importSessionID = ""
	importForce = false
	importDryRun = true

	oldStdout, oldStderr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	runErr := runImport(importCmd, []string{mdPath})
	_ = wOut.Close()
	_ = wErr.Close()
	os.Stdout, os.Stderr = oldStdout, oldStderr
	outBytes, _ := io.ReadAll(rOut)
	errBytes, _ := io.ReadAll(rErr)
	_ = rOut.Close()
	_ = rErr.Close()

	if runErr != nil {
		t.Fatalf("runImport error = %v", runErr)
	}
	if !strings.Contains(string(outBytes), "\"SessionID\"") ||
		!strings.Contains(string(outBytes), "33333333-4444-5555-6666-777777777777") {
		t.Errorf("json output = %s", outBytes)
	}
	if !strings.Contains(string(errBytes), "warning:") {
		t.Errorf("stderr = %q, want warning", errBytes)
	}
}
