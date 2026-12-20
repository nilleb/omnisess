package importer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

const defaultReaderBase = "https://r.jina.ai/"

const timestampToken = `(?:[A-Z][a-z]{2} \d{1,2}, )?\d{1,2}:\d{2} [AP]M`

var (
	uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

	headingRe     = regexp.MustCompile(`^### (.+?) (said|responded)(?::\s*(.*))?$`)
	tsLineRe      = regexp.MustCompile(`^` + timestampToken + `(?: ` + timestampToken + `)*$`)
	firstTSTokRe  = regexp.MustCompile(`^` + timestampToken)
	explicitTSRe  = regexp.MustCompile(`^([A-Z][a-z]{2}) (\d{1,2}), (\d{1,2}):(\d{2}) (AM|PM)$`)
	clockTSRe     = regexp.MustCompile(`^(\d{1,2}):(\d{2}) (AM|PM)$`)
	sharePathRe   = regexp.MustCompile(`^/share/([0-9a-fA-F-]+)/?$`)
	readerBaseEnv = "OMNISESS_SHARE_READER"
)

// ShareMessage is one normalized turn from a shared Claude conversation.
type ShareMessage struct {
	Role      model.Role
	Content   string
	Timestamp time.Time
}

// SharedConversation is the parsed transcript of a claude.ai share link.
type SharedConversation struct {
	ShareID  string
	Title    string
	Messages []ShareMessage
	Warnings []string
}

// IsUUID reports whether s is a canonical 8-4-4-4-12 UUID.
func IsUUID(s string) bool {
	return uuidRe.MatchString(s)
}

// ExtractShareID validates a claude.ai share URL and returns its conversation UUID.
func ExtractShareID(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", fmt.Errorf("invalid share URL: %w", err)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", fmt.Errorf("invalid share URL %q: expected https://claude.ai/share/<uuid>", rawURL)
	}
	host := strings.ToLower(u.Hostname())
	if host != "claude.ai" && host != "www.claude.ai" {
		return "", fmt.Errorf("invalid share URL %q: host must be claude.ai", rawURL)
	}
	m := sharePathRe.FindStringSubmatch(u.Path)
	if m == nil || !IsUUID(m[1]) {
		return "", fmt.Errorf("invalid share URL %q: expected https://claude.ai/share/<uuid>", rawURL)
	}
	return strings.ToLower(m[1]), nil
}

// httpClient is package-level so tests can inject transport failures.
var httpClient = &http.Client{Timeout: 45 * time.Second}

// readerEndpoint resolves the reader proxy base URL and joins the share URL.
func readerEndpoint(shareURL string) string {
	base := os.Getenv(readerBaseEnv)
	if base == "" {
		base = defaultReaderBase
	}
	if !strings.HasSuffix(base, "/") {
		base += "/"
	}
	return base + shareURL
}

// fetchShareMarkdown retrieves the rendered markdown for a share URL through
// the reader proxy (default r.jina.ai, override with OMNISESS_SHARE_READER).
func fetchShareMarkdown(ctx context.Context, shareURL string) (string, error) {
	target := readerEndpoint(shareURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", fmt.Errorf("build share request: %w", err)
	}
	req.Header.Set("Accept", "text/plain")
	req.Header.Set("User-Agent", "omnisess")

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch share link: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return "", fmt.Errorf("read share response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("fetch share link: reader returned HTTP %d", resp.StatusCode)
	}
	return string(body), nil
}

type rawShareBlock struct {
	role    model.Role
	snippet string
	tsRaw   string
	content string
}

// ParseShareMarkdown parses the rendered markdown of a claude.ai share page.
func ParseShareMarkdown(markdown string, now time.Time) (SharedConversation, error) {
	if now.IsZero() {
		now = time.Now()
	}

	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")

	var conv SharedConversation
	start := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "URL Source:"):
			if id, err := ExtractShareID(strings.TrimSpace(strings.TrimPrefix(trimmed, "URL Source:"))); err == nil {
				conv.ShareID = id
			}
		case strings.HasPrefix(trimmed, "Title:"):
			conv.Title = strings.TrimSpace(strings.TrimPrefix(trimmed, "Title:"))
		case trimmed == "Markdown Content:":
			start = i + 1
			goto parseBody
		}
	}
parseBody:
	if start == 0 && len(lines) > 0 {
		// Input has no reader preamble; treat the whole document as transcript.
		start = 0
	}

	var blocks []rawShareBlock
	var curLines []string
	var cur *rawShareBlock

	flush := func() {
		if cur == nil {
			return
		}
		bodyLines := trimBlankLines(curLines)
		tsRaw := ""
		if n := len(bodyLines); n > 0 {
			last := strings.TrimSpace(bodyLines[n-1])
			if tsLineRe.MatchString(last) {
				tsRaw = firstTSTokRe.FindString(last)
				bodyLines = trimBlankLines(bodyLines[:n-1])
			}
		}
		body := strings.TrimSpace(strings.Join(bodyLines, "\n"))
		content := body
		if content == "" {
			content = cur.snippet
		}
		blocks = append(blocks, rawShareBlock{
			role:    cur.role,
			snippet: cur.snippet,
			tsRaw:   tsRaw,
			content: content,
		})
		cur = nil
		curLines = nil
	}

	for _, line := range lines[start:] {
		trimmedRight := strings.TrimRight(line, " \t")
		if m := headingRe.FindStringSubmatch(trimmedRight); m != nil {
			flush()
			role := model.RoleUser
			if m[2] == "responded" {
				role = model.RoleAssistant
			}
			cur = &rawShareBlock{role: role, snippet: strings.TrimSpace(m[3])}
			continue
		}
		if cur != nil {
			curLines = append(curLines, trimmedRight)
		}
	}
	flush()

	if len(blocks) == 0 {
		return conv, fmt.Errorf("no messages found in shared conversation")
	}

	// Resolve timestamps sequentially (dates roll across midnight; year inferred).
	resolved := make([]ShareMessage, 0, len(blocks))
	var prev time.Time
	unavailable := 0
	for _, b := range blocks {
		if b.role == model.RoleAssistant && isUnavailableResponse(b.content) {
			unavailable++
			continue
		}
		if strings.TrimSpace(b.content) == "" {
			continue
		}
		ts := time.Time{}
		if b.tsRaw != "" {
			if t, err := parseShareTimestamp(b.tsRaw, prev, !prev.IsZero(), now); err == nil {
				ts = t
				prev = t
			} else {
				conv.Warnings = append(conv.Warnings, fmt.Sprintf("ignored unparseable timestamp %q", b.tsRaw))
			}
		}
		resolved = append(resolved, ShareMessage{
			Role:      b.role,
			Content:   b.content,
			Timestamp: ts,
		})
	}
	if len(resolved) == 0 {
		return conv, fmt.Errorf("no usable messages found in shared conversation")
	}
	if unavailable > 0 {
		conv.Warnings = append(conv.Warnings,
			fmt.Sprintf("skipped %d unavailable assistant response(s) from the share", unavailable))
	}

	fillMissingTimestamps(resolved, now)
	conv.Messages = mergeConsecutiveRoles(resolved)
	return conv, nil
}

func trimBlankLines(lines []string) []string {
	start := 0
	for start < len(lines) && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	end := len(lines)
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[start:end]
}

func isUnavailableResponse(content string) bool {
	s := strings.TrimSpace(content)
	return s == "This response didn't load." || s == "This response didn’t load."
}

func parseShareTimestamp(raw string, prev time.Time, hasPrev bool, now time.Time) (time.Time, error) {
	raw = strings.TrimSpace(raw)
	if tsLineRe.MatchString(raw) {
		raw = firstTSTokRe.FindString(raw)
	}
	if m := explicitTSRe.FindStringSubmatch(raw); m != nil {
		month, ok := parseShareMonth(m[1])
		if !ok {
			return time.Time{}, fmt.Errorf("unknown month %q", m[1])
		}
		day, _ := strconv.Atoi(m[2])
		hour, err := parseHour12(m[3], m[5])
		if err != nil {
			return time.Time{}, err
		}
		minute, _ := strconv.Atoi(m[4])
		year := now.Year()
		t := time.Date(year, month, day, hour, minute, 0, 0, time.Local)
		if t.After(now.Add(24 * time.Hour)) {
			t = time.Date(year-1, month, day, hour, minute, 0, 0, time.Local)
		}
		return t, nil
	}
	if m := clockTSRe.FindStringSubmatch(raw); m != nil {
		hour, err := parseHour12(m[1], m[3])
		if err != nil {
			return time.Time{}, err
		}
		minute, _ := strconv.Atoi(m[2])
		base := now.In(time.Local)
		if hasPrev {
			base = prev.In(time.Local)
		}
		t := time.Date(base.Year(), base.Month(), base.Day(), hour, minute, 0, 0, time.Local)
		if hasPrev && t.Before(prev) {
			t = t.AddDate(0, 0, 1)
		}
		return t, nil
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", raw)
}

func parseShareMonth(s string) (time.Month, bool) {
	months := map[string]time.Month{
		"Jan": time.January, "Feb": time.February, "Mar": time.March,
		"Apr": time.April, "May": time.May, "Jun": time.June,
		"Jul": time.July, "Aug": time.August, "Sep": time.September,
		"Oct": time.October, "Nov": time.November, "Dec": time.December,
	}
	m, ok := months[s]
	return m, ok
}

func parseHour12(hourStr, ampm string) (int, error) {
	h, _ := strconv.Atoi(hourStr)
	if h < 1 || h > 12 {
		return 0, fmt.Errorf("invalid hour %d", h)
	}
	if ampm == "AM" {
		if h == 12 {
			return 0, nil
		}
		return h, nil
	}
	if h == 12 {
		return 12, nil
	}
	return h + 12, nil
}

func fillMissingTimestamps(msgs []ShareMessage, now time.Time) {
	first := -1
	for i := range msgs {
		if !msgs[i].Timestamp.IsZero() {
			first = i
			break
		}
	}
	if first == -1 {
		for i := range msgs {
			msgs[i].Timestamp = now
		}
		return
	}
	for i := 0; i < first; i++ {
		msgs[i].Timestamp = msgs[first].Timestamp
	}
	last := msgs[first].Timestamp
	for i := first + 1; i < len(msgs); i++ {
		if msgs[i].Timestamp.IsZero() {
			msgs[i].Timestamp = last
			continue
		}
		last = msgs[i].Timestamp
	}
}

// mergeConsecutiveRoles collapses adjacent same-role turns so the transcript
// stays alternating and valid for Claude Code resume. User runs keep their
// earliest timestamp; assistant runs keep their latest.
func mergeConsecutiveRoles(msgs []ShareMessage) []ShareMessage {
	out := make([]ShareMessage, 0, len(msgs))
	for _, m := range msgs {
		if len(out) > 0 && out[len(out)-1].Role == m.Role {
			last := &out[len(out)-1]
			last.Content += "\n\n" + m.Content
			if m.Role != model.RoleUser {
				last.Timestamp = m.Timestamp
			}
			continue
		}
		out = append(out, m)
	}
	return out
}
