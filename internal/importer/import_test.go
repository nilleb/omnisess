package importer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

const sampleShareUUID = "11111111-2222-3333-4444-555555555555"

func TestImportFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	project := t.TempDir()

	res, err := ImportFile(filepath.Join("testdata", "share_sample.md"), Options{
		ProjectDir: project,
		Now:        time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local),
	})
	if err != nil {
		t.Fatalf("ImportFile error = %v", err)
	}
	if res.SessionID != sampleShareUUID {
		t.Errorf("SessionID = %q, want %q", res.SessionID, sampleShareUUID)
	}
	if res.Project != project {
		t.Errorf("Project = %q, want %q", res.Project, project)
	}
	if res.Messages != 9 {
		t.Errorf("Messages = %d, want 9", res.Messages)
	}
	if res.DryRun {
		t.Error("DryRun = true, want false")
	}
	if _, err := os.Stat(res.FilePath); err != nil {
		t.Errorf("imported file missing: %v", err)
	}
	if len(res.Warnings) != 1 {
		t.Errorf("Warnings = %v, want 1", res.Warnings)
	}
}

func TestImportFile_SessionIDOverrideAndDryRun(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	project := t.TempDir()

	override := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	res, err := ImportFile(filepath.Join("testdata", "share_sample.md"), Options{
		ProjectDir: project,
		SessionID:  override,
		DryRun:     true,
		Now:        time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local),
	})
	if err != nil {
		t.Fatalf("ImportFile error = %v", err)
	}
	if res.SessionID != override {
		t.Errorf("SessionID = %q, want %q", res.SessionID, override)
	}
	if !res.DryRun {
		t.Error("DryRun = false, want true")
	}
	if res.FilePath == "" || !strings.HasSuffix(res.FilePath, override+".jsonl") {
		t.Errorf("FilePath = %q", res.FilePath)
	}
	if _, err := os.Stat(res.FilePath); !os.IsNotExist(err) {
		t.Errorf("dry run wrote file: stat err = %v", err)
	}
}

func TestImportMarkdown_Validation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	md := "### bob said: hello\n\nhello\n\n### Claude responded: hi\n\nhi\n"

	if _, err := ImportMarkdown(md, Options{Now: time.Now()}); err == nil {
		t.Error("expected error when session id is missing")
	}
	if _, err := ImportMarkdown(md, Options{SessionID: "bad-id", Now: time.Now()}); err == nil {
		t.Error("expected error for invalid session id")
	}
}

func TestImportFile_MissingFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := ImportFile(filepath.Join(t.TempDir(), "nope.md"), Options{}); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestImportURL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	project := t.TempDir()

	fixture, err := os.ReadFile(filepath.Join("testdata", "share_sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	var requestedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestedPath = r.URL.Path
		_, _ = w.Write(fixture)
	}))
	defer srv.Close()
	t.Setenv(readerBaseEnv, srv.URL)

	shareURL := "https://claude.ai/share/" + sampleShareUUID
	res, err := ImportURL(context.Background(), shareURL, Options{
		ProjectDir: project,
		Now:        time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local),
	})
	if err != nil {
		t.Fatalf("ImportURL error = %v", err)
	}
	if res.SessionID != sampleShareUUID {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if !strings.Contains(requestedPath, shareURL) {
		t.Errorf("reader request path = %q, want it to include %q", requestedPath, shareURL)
	}
	if _, err := os.Stat(res.FilePath); err != nil {
		t.Errorf("imported file missing: %v", err)
	}
}

func TestImportURL_Errors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	t.Run("invalid url", func(t *testing.T) {
		if _, err := ImportURL(context.Background(), "https://example.com/share/"+sampleShareUUID, Options{}); err == nil {
			t.Fatal("expected error for invalid share URL")
		}
	})

	t.Run("reader http error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "nope", http.StatusBadGateway)
		}))
		defer srv.Close()
		t.Setenv(readerBaseEnv, srv.URL)
		if _, err := ImportURL(context.Background(), "https://claude.ai/share/"+sampleShareUUID, Options{}); err == nil {
			t.Fatal("expected error for non-2xx reader response")
		}
	})

	t.Run("reader unreachable", func(t *testing.T) {
		t.Setenv(readerBaseEnv, "http://127.0.0.1:1/")
		if _, err := ImportURL(context.Background(), "https://claude.ai/share/"+sampleShareUUID, Options{}); err == nil {
			t.Fatal("expected error for unreachable reader")
		}
	})
}

func TestImportMarkdown_Defaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	md := "### alice said: hello\n\nhello\n\n### Claude responded: hi\n\nhi\n"
	res, err := ImportMarkdown(md, Options{
		SessionID:  sampleShareUUID,
		ProjectDir: "",
		DryRun:     true,
		// Now left zero to exercise default time.Now()
	})
	if err != nil {
		t.Fatalf("ImportMarkdown error = %v", err)
	}
	if res.SessionID != sampleShareUUID {
		t.Errorf("SessionID = %q", res.SessionID)
	}
	if res.Project == "" || !filepath.IsAbs(res.Project) {
		t.Errorf("Project = %q, want absolute path", res.Project)
	}
}

func TestImportMarkdown_ParseError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := ImportMarkdown("no messages here", Options{SessionID: sampleShareUUID}); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestImportMarkdown_GetwdError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	orig := getwd
	getwd = func() (string, error) { return "", errors.New("no cwd") }
	t.Cleanup(func() { getwd = orig })

	md := "### alice said: hello\n\nhello\n"
	if _, err := ImportMarkdown(md, Options{SessionID: sampleShareUUID, DryRun: true}); err == nil {
		t.Fatal("expected getwd error")
	}
}

func TestImportMarkdown_UpdatedAtClampedToStartedAt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	md := "### alice said: first\n\nfirst\n\nDec 20, 10:00 AM\n\n" +
		"### Claude responded: second\n\nsecond\n\nDec 19, 9:00 AM\n"
	res, err := ImportMarkdown(md, Options{
		SessionID:  sampleShareUUID,
		ProjectDir: t.TempDir(),
		Now:        time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local),
	})
	if err != nil {
		t.Fatalf("ImportMarkdown error = %v", err)
	}
	if !res.UpdatedAt.Equal(res.StartedAt) {
		t.Errorf("UpdatedAt = %v, StartedAt = %v, want equal", res.UpdatedAt, res.StartedAt)
	}
}

func TestImportMarkdown_DryRunHomeError(t *testing.T) {
	t.Setenv("HOME", "")
	md := "### alice said: hello\n\nhello\n"
	if _, err := ImportMarkdown(md, Options{
		SessionID:  sampleShareUUID,
		ProjectDir: t.TempDir(),
		DryRun:     true,
	}); err == nil {
		t.Fatal("expected home dir error")
	}
}

func TestImportFile_DuplicateWithoutForce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	project := t.TempDir()
	src := filepath.Join("testdata", "share_sample.md")
	if _, err := ImportFile(src, Options{ProjectDir: project, Now: time.Now()}); err != nil {
		t.Fatalf("first import error = %v", err)
	}
	if _, err := ImportFile(src, Options{ProjectDir: project, Now: time.Now()}); err == nil {
		t.Fatal("expected duplicate import error without --force")
	}
	if _, err := ImportFile(src, Options{ProjectDir: project, Now: time.Now(), Force: true}); err != nil {
		t.Fatalf("forced import error = %v", err)
	}
}

func TestReaderEndpoint(t *testing.T) {
	t.Setenv(readerBaseEnv, "")
	got := readerEndpoint("https://claude.ai/share/" + sampleShareUUID)
	want := defaultReaderBase + "https://claude.ai/share/" + sampleShareUUID
	if got != want {
		t.Errorf("readerEndpoint = %q, want %q", got, want)
	}

	t.Setenv(readerBaseEnv, "http://reader.local")
	got = readerEndpoint("https://claude.ai/share/" + sampleShareUUID)
	want = "http://reader.local/https://claude.ai/share/" + sampleShareUUID
	if got != want {
		t.Errorf("readerEndpoint = %q, want %q", got, want)
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read boom") }
func (failingReader) Close() error             { return nil }

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchShareMarkdown_RequestBuildError(t *testing.T) {
	t.Setenv(readerBaseEnv, "http://%zz")
	if _, err := fetchShareMarkdown(context.Background(), "https://claude.ai/share/"+sampleShareUUID); err == nil {
		t.Fatal("expected request build error")
	}
}

func TestFetchShareMarkdown_ReadError(t *testing.T) {
	t.Setenv(readerBaseEnv, "http://reader.local")
	origTransport := httpClient.Transport
	httpClient.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(failingReader{}),
		}, nil
	})
	t.Cleanup(func() { httpClient.Transport = origTransport })

	if _, err := fetchShareMarkdown(context.Background(), "https://claude.ai/share/"+sampleShareUUID); err == nil {
		t.Fatal("expected read error")
	}
}

func TestParseShareMarkdown_EdgeCases(t *testing.T) {
	t.Run("zero now uses current time", func(t *testing.T) {
		md := "### alice said: hi\n\nhi\n"
		conv, err := ParseShareMarkdown(md, time.Time{})
		if err != nil || len(conv.Messages) != 1 {
			t.Fatalf("conv=%+v err=%v", conv, err)
		}
	})

	t.Run("empty block is skipped", func(t *testing.T) {
		md := "### alice said: hi\n\nhi\n\n### Claude responded\n\n\n### alice said: again\n\nagain\n"
		conv, err := ParseShareMarkdown(md, time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local))
		if err != nil {
			t.Fatal(err)
		}
		if len(conv.Messages) != 1 {
			t.Fatalf("got %d messages, want 1 merged user turn: %+v", len(conv.Messages), conv.Messages)
		}
		if !strings.Contains(conv.Messages[0].Content, "again") {
			t.Errorf("merged content = %q, want it to include second prompt", conv.Messages[0].Content)
		}
	})

	t.Run("unparseable timestamp warning", func(t *testing.T) {
		md := "### alice said: hi\n\nhi\n\n### Claude responded: ok\n\nok\n\nXyz 19, 11:45 AM\n"
		conv, err := ParseShareMarkdown(md, time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local))
		if err != nil {
			t.Fatal(err)
		}
		if len(conv.Warnings) == 0 {
			t.Fatal("expected warning for unparseable timestamp")
		}
		if conv.Messages[1].Role != model.RoleAssistant {
			t.Errorf("second message role = %q", conv.Messages[1].Role)
		}
	})

	t.Run("all missing timestamps use now", func(t *testing.T) {
		now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
		md := "### alice said: hi\n\nhi\n\n### Claude responded: yo\n\nyo\n"
		conv, err := ParseShareMarkdown(md, now)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range conv.Messages {
			if !m.Timestamp.Equal(now) {
				t.Errorf("message %d timestamp = %v, want %v", i, m.Timestamp, now)
			}
		}
	})
}
