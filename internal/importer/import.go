package importer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Options controls a share import.
type Options struct {
	ProjectDir string    // target project directory (default: current directory)
	SessionID  string    // override session UUID (default: share UUID)
	Force      bool      // overwrite an existing session file
	DryRun     bool      // parse and validate without writing
	Now        time.Time // clock injection for tests; zero means time.Now()
}

// Result describes an imported session.
type Result struct {
	SessionID string
	Project   string
	FilePath  string
	Messages  int
	StartedAt time.Time
	UpdatedAt time.Time
	DryRun    bool
	Warnings  []string
}

// ImportURL fetches a claude.ai share link and imports it as a Claude Code
// session.
func ImportURL(ctx context.Context, shareURL string, opts Options) (Result, error) {
	shareID, err := ExtractShareID(shareURL)
	if err != nil {
		return Result{}, err
	}
	markdown, err := fetchShareMarkdown(ctx, shareURL)
	if err != nil {
		return Result{}, err
	}
	return importConversation(markdown, shareID, opts)
}

// ImportFile reads a saved rendered share transcript (markdown) from disk and
// imports it as a Claude Code session.
func ImportFile(path string, opts Options) (Result, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{}, fmt.Errorf("read share markdown: %w", err)
	}
	return importConversation(string(data), "", opts)
}

var getwd = os.Getwd

func absolutePath(p string) (string, error) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	wd, err := getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(wd, p), nil
}

// ImportMarkdown imports a rendered share transcript from a string.
func ImportMarkdown(markdown string, opts Options) (Result, error) {
	return importConversation(markdown, "", opts)
}

func importConversation(markdown, fallbackID string, opts Options) (Result, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}

	conv, err := ParseShareMarkdown(markdown, now)
	if err != nil {
		return Result{}, err
	}

	sessionID := strings.TrimSpace(opts.SessionID)
	if sessionID == "" {
		sessionID = fallbackID
	}
	if sessionID == "" {
		sessionID = conv.ShareID
	}
	sessionID = strings.ToLower(sessionID)
	if sessionID == "" {
		return Result{}, fmt.Errorf("cannot determine session id: pass --session-id or use a transcript with a share URL")
	}
	if !IsUUID(sessionID) {
		return Result{}, fmt.Errorf("invalid session id %q: expected a UUID", sessionID)
	}

	projectDir := strings.TrimSpace(opts.ProjectDir)
	if projectDir == "" {
		projectDir = "."
	}
	absProject, err := absolutePath(projectDir)
	if err != nil {
		return Result{}, fmt.Errorf("resolve project dir: %w", err)
	}

	res := Result{
		SessionID: sessionID,
		Project:   absProject,
		Messages:  len(conv.Messages),
		StartedAt: conv.Messages[0].Timestamp,
		UpdatedAt: conv.Messages[len(conv.Messages)-1].Timestamp,
		DryRun:    opts.DryRun,
		Warnings:  append([]string(nil), conv.Warnings...),
	}
	if res.UpdatedAt.Before(res.StartedAt) {
		res.UpdatedAt = res.StartedAt
	}

	if opts.DryRun {
		path, err := ClaudeSessionPath(absProject, sessionID)
		if err != nil {
			return Result{}, err
		}
		res.FilePath = path
		return res, nil
	}

	path, err := WriteClaudeSession(absProject, sessionID, conv.Messages, opts.Force)
	if err != nil {
		return Result{}, err
	}
	res.FilePath = path
	return res, nil
}
