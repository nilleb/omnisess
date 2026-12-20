package importer

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

func TestExtractShareID(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{
			name:  "standard share url",
			input: "https://claude.ai/share/D65EC0AF-FBDD-4B31-BBDD-0F89FD52255F",
			want:  "d65ec0af-fbdd-4b31-bbdd-0f89fd52255f",
		},
		{
			name:  "trailing slash and query",
			input: "https://claude.ai/share/11111111-2222-3333-4444-555555555555/?utm=1",
			want:  "11111111-2222-3333-4444-555555555555",
		},
		{
			name:  "www host",
			input: "https://www.claude.ai/share/11111111-2222-3333-4444-555555555555",
			want:  "11111111-2222-3333-4444-555555555555",
		},
		{
			name:    "wrong host",
			input:   "https://example.com/share/11111111-2222-3333-4444-555555555555",
			wantErr: true,
		},
		{
			name:    "wrong path",
			input:   "https://claude.ai/chat/11111111-2222-3333-4444-555555555555",
			wantErr: true,
		},
		{
			name:    "not a uuid",
			input:   "https://claude.ai/share/not-a-uuid",
			wantErr: true,
		},
		{
			name:    "unparseable url",
			input:   "http://[::1",
			wantErr: true,
		},
		{
			name:    "not a url",
			input:   "garbage",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExtractShareID(tt.input)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ExtractShareID(%q) error = nil, want error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("ExtractShareID(%q) error = %v", tt.input, err)
			}
			if got != tt.want {
				t.Errorf("ExtractShareID(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestParseShareMarkdown_Sample(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "share_sample.md"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	conv, err := ParseShareMarkdown(string(data), now)
	if err != nil {
		t.Fatalf("ParseShareMarkdown error = %v", err)
	}

	if conv.ShareID != "11111111-2222-3333-4444-555555555555" {
		t.Errorf("ShareID = %q", conv.ShareID)
	}

	want := []struct {
		role    model.Role
		content string
		ts      time.Time
	}{
		{
			role:    model.RoleUser,
			content: "first prompt",
			ts:      time.Date(2026, 12, 19, 11, 45, 0, 0, time.Local),
		},
		{
			role:    model.RoleAssistant,
			content: "answer one body\n\nsecond part body",
			ts:      time.Date(2026, 12, 19, 11, 45, 0, 0, time.Local),
		},
		{
			role:    model.RoleUser,
			content: "short reply",
			ts:      time.Date(2026, 12, 19, 11, 45, 0, 0, time.Local),
		},
		{
			role:    model.RoleAssistant,
			content: "short",
			ts:      time.Date(2026, 12, 19, 11, 47, 0, 0, time.Local),
		},
		{
			role:    model.RoleUser,
			content: "follow up line one\nfollow up line two",
			ts:      time.Date(2026, 12, 19, 12, 13, 0, 0, time.Local),
		},
		{
			role:    model.RoleAssistant,
			content: "## Heading inside the answer\n\nSome *markdown* body.",
			ts:      time.Date(2026, 12, 19, 12, 13, 0, 0, time.Local),
		},
		{
			role:    model.RoleUser,
			content: "late question",
			ts:      time.Date(2026, 12, 20, 1, 48, 0, 0, time.Local),
		},
		{
			role:    model.RoleAssistant,
			content: "late answer body",
			ts:      time.Date(2026, 12, 20, 1, 48, 0, 0, time.Local),
		},
		{
			role:    model.RoleUser,
			content: "second late prompt",
			ts:      time.Date(2026, 12, 20, 1, 49, 0, 0, time.Local),
		},
	}

	if len(conv.Messages) != len(want) {
		t.Fatalf("got %d messages, want %d", len(conv.Messages), len(want))
	}
	for i, w := range want {
		got := conv.Messages[i]
		if got.Role != w.role {
			t.Errorf("message %d role = %q, want %q", i, got.Role, w.role)
		}
		if got.Content != w.content {
			t.Errorf("message %d content = %q, want %q", i, got.Content, w.content)
		}
		if !got.Timestamp.Equal(w.ts) {
			t.Errorf("message %d timestamp = %v, want %v", i, got.Timestamp, w.ts)
		}
	}

	if len(conv.Warnings) != 1 {
		t.Errorf("warnings = %v, want 1 warning about skipped response", conv.Warnings)
	}
}

func TestParseShareMarkdown_NoPreamble(t *testing.T) {
	md := "### bob said: hello\n\nhello\n\n### Claude responded: hi\n\nhi\n\n1:00 PM\n"
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local)
	conv, err := ParseShareMarkdown(md, now)
	if err != nil {
		t.Fatalf("ParseShareMarkdown error = %v", err)
	}
	if conv.ShareID != "" {
		t.Errorf("ShareID = %q, want empty", conv.ShareID)
	}
	if len(conv.Messages) != 2 {
		t.Fatalf("got %d messages, want 2", len(conv.Messages))
	}
	if conv.Messages[0].Content != "hello" || conv.Messages[1].Content != "hi" {
		t.Errorf("unexpected contents: %+v", conv.Messages)
	}
}

func TestParseShareMarkdown_Errors(t *testing.T) {
	tests := []struct {
		name    string
		md      string
		wantErr bool
	}{
		{name: "empty", md: "", wantErr: true},
		{name: "no headings", md: "Title: Claude\n\nMarkdown Content:\njust text\n", wantErr: true},
		{
			name:    "only unavailable response",
			md:      "### Claude responded\n\nThis response didn't load.\n\n4:20 AM\n",
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseShareMarkdown(tt.md, time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local))
			if tt.wantErr && err == nil {
				t.Fatal("expected error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestParseShareTimestamp(t *testing.T) {
	baseNow := time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)
	tests := []struct {
		name    string
		raw     string
		prev    time.Time
		hasPrev bool
		now     time.Time
		want    time.Time
		wantErr bool
	}{
		{
			name: "explicit date same year",
			raw:  "Dec 19, 11:45 AM",
			now:  baseNow,
			want: time.Date(2026, 12, 19, 11, 45, 0, 0, time.Local),
		},
		{
			name: "explicit date rolls back future year",
			raw:  "Dec 19, 11:45 AM",
			now:  time.Date(2027, 1, 2, 10, 0, 0, 0, time.Local),
			want: time.Date(2026, 12, 19, 11, 45, 0, 0, time.Local),
		},
		{
			name: "duplicated explicit timestamp",
			raw:  "Dec 19, 12:13 PM Dec 19, 12:13 PM",
			now:  baseNow,
			want: time.Date(2026, 12, 19, 12, 13, 0, 0, time.Local),
		},
		{
			name:    "time only same day",
			raw:     "5:01 PM",
			prev:    time.Date(2026, 12, 19, 17, 0, 0, 0, time.Local),
			hasPrev: true,
			now:     baseNow,
			want:    time.Date(2026, 12, 19, 17, 1, 0, 0, time.Local),
		},
		{
			name:    "time only rolls over midnight",
			raw:     "1:48 AM",
			prev:    time.Date(2026, 12, 19, 17, 8, 0, 0, time.Local),
			hasPrev: true,
			now:     baseNow,
			want:    time.Date(2026, 12, 20, 1, 48, 0, 0, time.Local),
		},
		{
			name:    "midnight hour",
			raw:     "12:05 AM",
			prev:    time.Date(2026, 12, 19, 23, 59, 0, 0, time.Local),
			hasPrev: true,
			now:     baseNow,
			want:    time.Date(2026, 12, 20, 0, 5, 0, 0, time.Local),
		},
		{
			name: "noon hour",
			raw:  "12:05 PM",
			now:  baseNow,
			want: time.Date(2026, 12, 20, 12, 5, 0, 0, time.Local),
		},
		{
			name:    "bad month",
			raw:     "Xyz 19, 11:45 AM",
			now:     baseNow,
			wantErr: true,
		},
		{
			name:    "explicit invalid hour",
			raw:     "Dec 19, 13:45 PM",
			now:     baseNow,
			wantErr: true,
		},
		{
			name:    "clock invalid hour",
			raw:     "13:00 PM",
			now:     baseNow,
			wantErr: true,
		},
		{
			name:    "garbage",
			raw:     "not a time",
			now:     baseNow,
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseShareTimestamp(tt.raw, tt.prev, tt.hasPrev, tt.now)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !got.Equal(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
