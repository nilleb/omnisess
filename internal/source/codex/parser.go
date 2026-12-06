package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/psacc/omnisess/internal/model"
)

// historyEntry represents a single line in ~/.codex/history.jsonl.
type historyEntry struct {
	SessionID string `json:"session_id"` // UUID
	Ts        int64  `json:"ts"`         // Unix seconds
	Text      string `json:"text"`       // user prompt (truncated)
}

// sessionLine represents a single line in a Codex session JSONL file.
// Lines are one of: session_meta, response_item, or other (skipped).
type sessionLine struct {
	Timestamp string          `json:"timestamp"` // ISO 8601
	Type      string          `json:"type"`      // "session_meta", "response_item", "event_msg", ...
	Payload   json.RawMessage `json:"payload"`
}

// sessionMetaPayload holds the fields from a session_meta line's payload.
type sessionMetaPayload struct {
	CWD string `json:"cwd"`
}

// responseItemPayload holds the fields from a response_item line's payload.
// payload.type == "message" carries conversation content; the
// function_call / custom_tool_call types and their *_output counterparts
// (joined on call_id) carry tool calls.
type responseItemPayload struct {
	Type    string            `json:"type"` // "message", "function_call", "custom_tool_call", ...
	Role    string            `json:"role"` // "user" → RoleUser, "developer" → RoleSystem, "assistant" → RoleAssistant
	Content []responseContent `json:"content"`

	CallID    string          `json:"call_id"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"` // function_call: JSON-encoded arguments
	Input     string          `json:"input"`     // custom_tool_call: free-form input
	Output    json.RawMessage `json:"output"`    // *_output: string or structured content
}

// responseContent is a single element of a response_item payload's content array.
type responseContent struct {
	Type string `json:"type"` // "input_text", "text", etc.
	Text string `json:"text"`
}

// parseHistoryLine parses a single line from ~/.codex/history.jsonl.
func parseHistoryLine(line []byte) (*historyEntry, error) {
	var entry historyEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return nil, fmt.Errorf("parse codex history line: %w", err)
	}
	return &entry, nil
}

// findSessionFile locates the JSONL session file for a given session ID by
// globbing ~/.codex/sessions/YYYY/MM/DD/*-<sessionID>.jsonl.
// The path has 4 levels under sessions/ (year/month/day/file), so the pattern
// uses 4 wildcards. Returns the first match or empty string if not found.
func findSessionFile(homeDir, sessionID string) string {
	pattern := filepath.Join(homeDir, ".codex", "sessions", "*", "*", "*", "*-"+sessionID+".jsonl")
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		return ""
	}
	return matches[0]
}

// extractSessionIDFromPath extracts the UUID from a Codex session file path.
// Path pattern: .../rollout-<datetime>-<uuid>.jsonl
// The UUID is everything after the last '-' in the base filename (without .jsonl),
// but Codex UUIDs are formatted as 8-4-4-4-12 hex so we split on the first '-'
// after "rollout-<datetime>-" prefix.
//
// Simpler: the session ID is the last 36 characters of the stem (UUID length).
func extractSessionIDFromPath(path string) string {
	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, ".jsonl")
	// UUID is 36 chars: 8-4-4-4-12 with dashes = 32 hex + 4 dashes
	if len(stem) >= 36 {
		candidate := stem[len(stem)-36:]
		// Basic UUID format check: position 8, 13, 18, 23 should be '-'
		if len(candidate) == 36 &&
			candidate[8] == '-' && candidate[13] == '-' &&
			candidate[18] == '-' && candidate[23] == '-' {
			return candidate
		}
	}
	return stem
}

// readSessionCwd reads only the first line of a Codex session file to extract
// the cwd from the session_meta payload. This is cheap (one line) and avoids
// parsing the full file during List().
func readSessionCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 256*1024)
	if !scanner.Scan() {
		return ""
	}
	var sl sessionLine
	if err := json.Unmarshal(scanner.Bytes(), &sl); err != nil || sl.Type != "session_meta" {
		return ""
	}
	var meta sessionMetaPayload
	if err := json.Unmarshal(sl.Payload, &meta); err != nil {
		return ""
	}
	return meta.CWD
}

// parseSessionFile reads a Codex session JSONL file and returns all conversation
// messages and the cwd (project path from session_meta). Only response_item
// lines with payload.type == "message" are used; event_msg lines are skipped
// to avoid duplicates (both types carry the same conversation content).
func parseSessionFile(path string) ([]model.Message, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", fmt.Errorf("open codex session file %s: %w", path, err)
	}
	defer f.Close()

	var messages []model.Message
	var cwd string
	calls := map[string][2]int{} // call_id → (message index, tool-call index)

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var sl sessionLine
		if err := json.Unmarshal(line, &sl); err != nil {
			continue // skip malformed lines
		}

		ts := parseCodexTimestamp(sl.Timestamp)

		switch sl.Type {
		case "session_meta":
			if cwd == "" {
				var meta sessionMetaPayload
				if err := json.Unmarshal(sl.Payload, &meta); err == nil {
					cwd = meta.CWD
				}
			}

		case "response_item":
			var rip responseItemPayload
			if err := json.Unmarshal(sl.Payload, &rip); err != nil {
				continue
			}
			switch rip.Type {
			case "function_call", "custom_tool_call":
				input := rip.Arguments
				if rip.Type == "custom_tool_call" {
					input = rip.Input
				}
				messages = appendToolCall(messages, calls, rip.CallID, model.ToolCall{
					ID: rip.CallID, Name: rip.Name, Input: input,
				}, ts)
				continue
			case "function_call_output", "custom_tool_call_output":
				if pos, ok := calls[rip.CallID]; ok {
					tc := &messages[pos[0]].ToolCalls[pos[1]]
					tc.Output = rawOutput(rip.Output)
					tc.IsError = nonZeroExit(tc.Output)
				}
				continue
			case "message":
			default:
				continue
			}
			role := mapResponseItemRole(rip.Role)
			if role == "" {
				continue
			}
			content := extractResponseContent(rip.Content)
			messages = append(messages, model.Message{
				Role:      role,
				Content:   content,
				Timestamp: ts,
			})

		}
	}

	if err := scanner.Err(); err != nil {
		return messages, cwd, fmt.Errorf("scan codex session file %s: %w", path, err)
	}

	return messages, cwd, nil
}

// appendToolCall attaches tc to the trailing assistant message, starting an
// empty one when the call is not preceded by assistant text, and records its
// position under callID so the matching output can be joined later.
func appendToolCall(messages []model.Message, calls map[string][2]int, callID string, tc model.ToolCall, ts time.Time) []model.Message {
	if len(messages) == 0 || messages[len(messages)-1].Role != model.RoleAssistant {
		messages = append(messages, model.Message{Role: model.RoleAssistant, Timestamp: ts})
	}
	last := &messages[len(messages)-1]
	last.ToolCalls = append(last.ToolCalls, tc)
	if callID != "" {
		calls[callID] = [2]int{len(messages) - 1, len(last.ToolCalls) - 1}
	}
	return messages
}

// rawOutput returns a tool output as text: JSON strings are unquoted,
// structured outputs are kept as raw JSON.
func rawOutput(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return string(raw)
}

// exitCodeRe matches the exit status exec-style tools report in their
// output, whether the surrounding JSON is raw or escaped (`\"exit_code\":1`).
var exitCodeRe = regexp.MustCompile(`exit_code\\*":\s*(-?\d+)`)

// nonZeroExit reports whether a tool output records a non-zero exit code.
// Outputs without one (most non-exec tools) are not errors.
func nonZeroExit(output string) bool {
	m := exitCodeRe.FindStringSubmatch(output)
	return m != nil && m[1] != "0"
}

// mapResponseItemRole maps a response_item payload role to a model.Role.
// "user" → RoleUser, "developer" (system/AGENTS instructions) → RoleSystem,
// "assistant" → RoleAssistant, others → "".
func mapResponseItemRole(role string) model.Role {
	switch role {
	case "user":
		return model.RoleUser
	case "developer":
		return model.RoleSystem
	case "assistant":
		return model.RoleAssistant
	default:
		return ""
	}
}

// extractResponseContent concatenates text from a response_item content array.
func extractResponseContent(content []responseContent) string {
	var parts []string
	for _, c := range content {
		if c.Text != "" {
			parts = append(parts, c.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// parseCodexTimestamp parses an ISO 8601 timestamp string from a Codex session file.
func parseCodexTimestamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z",
		"2006-01-02T15:04:05Z",
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}
