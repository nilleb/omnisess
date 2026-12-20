package importer

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/psacc/omnisess/internal/model"
)

const claudeTimestampLayout = "2006-01-02T15:04:05.000Z"

// ClaudeProjectDirName encodes an absolute project path the way Claude Code
// names project directories: '/' and '.' become '-'.
func ClaudeProjectDirName(projectPath string) string {
	encoded := strings.ReplaceAll(projectPath, "/", "-")
	return strings.ReplaceAll(encoded, ".", "-")
}

// Hooks keep OS/IO error branches testable while the defaults are the real
// stdlib functions.
var (
	statPath    = os.Stat
	mkdirAll    = os.MkdirAll
	createTemp  = os.CreateTemp
	renameFile  = os.Rename
	randRead    = rand.Read
	jsonEncode  = func(enc *json.Encoder, v interface{}) error { return enc.Encode(v) }
	flushWriter = func(w *bufio.Writer) error { return w.Flush() }
	chmodFile   = func(f *os.File, mode os.FileMode) error { return f.Chmod(mode) }
	closeFile   = func(f *os.File) error { return f.Close() }
)

// ClaudeSessionPath returns the path where Claude Code stores the session file
// for the given absolute project directory and session ID.
func ClaudeSessionPath(projectDir, sessionID string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".claude", "projects", ClaudeProjectDirName(projectDir), sessionID+".jsonl"), nil
}

type claudeSessionLine struct {
	ParentUUID  *string              `json:"parentUuid"`
	IsSidechain bool                 `json:"isSidechain"`
	UserType    string               `json:"userType,omitempty"`
	Type        string               `json:"type"`
	Message     claudeSessionMessage `json:"message"`
	UUID        string               `json:"uuid"`
	Timestamp   string               `json:"timestamp"`
	SessionID   string               `json:"sessionId"`
	CWD         string               `json:"cwd"`
	Version     string               `json:"version,omitempty"`
}

type claudeSessionMessage struct {
	Role    string      `json:"role"`
	Content interface{} `json:"content"`
}

type claudeTextBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// WriteClaudeSession atomically writes a new Claude Code session JSONL file.
// It refuses to overwrite an existing file unless force is true.
func WriteClaudeSession(projectDir, sessionID string, messages []ShareMessage, force bool) (string, error) {
	if len(messages) == 0 {
		return "", fmt.Errorf("no messages to write")
	}
	path, err := ClaudeSessionPath(projectDir, sessionID)
	if err != nil {
		return "", err
	}
	if !force {
		if _, err := statPath(path); err == nil {
			return "", fmt.Errorf("session already exists: %s (use --force to overwrite)", path)
		} else if !os.IsNotExist(err) {
			return "", fmt.Errorf("stat session path: %w", err)
		}
	}
	if err := mkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", fmt.Errorf("create claude project dir: %w", err)
	}

	tmp, err := createTemp(filepath.Dir(path), ".omnisess-import-*.jsonl")
	if err != nil {
		return "", fmt.Errorf("create temp session file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}

	w := bufio.NewWriter(tmp)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)

	var prevUUID *string
	for _, msg := range messages {
		msgUUID, err := newUUID()
		if err != nil {
			cleanup()
			return "", fmt.Errorf("generate message uuid: %w", err)
		}
		var content interface{}
		if msg.Role == model.RoleAssistant {
			content = []claudeTextBlock{{Type: "text", Text: msg.Content}}
		} else {
			content = msg.Content
		}
		line := claudeSessionLine{
			ParentUUID:  prevUUID,
			IsSidechain: false,
			UserType:    "external",
			Type:        string(msg.Role),
			Message: claudeSessionMessage{
				Role:    string(msg.Role),
				Content: content,
			},
			UUID:      msgUUID,
			Timestamp: msg.Timestamp.UTC().Format(claudeTimestampLayout),
			SessionID: sessionID,
			CWD:       projectDir,
		}
		if err := jsonEncode(enc, line); err != nil {
			cleanup()
			return "", fmt.Errorf("encode session line: %w", err)
		}
		u := msgUUID
		prevUUID = &u
	}
	if err := flushWriter(w); err != nil {
		cleanup()
		return "", fmt.Errorf("flush session file: %w", err)
	}
	if err := chmodFile(tmp, 0o600); err != nil {
		cleanup()
		return "", fmt.Errorf("chmod session file: %w", err)
	}
	if err := closeFile(tmp); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("close session file: %w", err)
	}
	if err := renameFile(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("write session file: %w", err)
	}
	return path, nil
}

// newUUID returns a random RFC 4122 version 4 UUID using crypto/rand.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := randRead(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
