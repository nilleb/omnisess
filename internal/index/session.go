package index

import "time"

// Session is the source-agnostic payload an Index writer needs to populate
// session_metadata + tool_calls rows. Callers convert their source-specific
// model.Session into this shape before calling EnsureSession.
//
// The split matters for two reasons:
//  1. index never imports any source package (parallels the cmd → source flow)
//  2. it makes the writer trivially testable with synthetic inputs
type Session struct {
	ConversationID string
	ProviderName   string // 'anthropic' for Claude
	Tool           string // omnisess tool name ("claude", "opencode", …)
	Project        string
	Branch         string
	Title          string
	RequestModel   string
	ResponseModel  string
	StartedAt      time.Time
	UpdatedAt      time.Time

	// Token usage rolled up from all assistant messages.
	TotalInputTokens       int
	TotalOutputTokens      int
	TotalCacheCreateTokens int
	TotalCacheReadTokens   int

	ToolCalls []ToolCallRow
	Messages  []MessageRow
}

// MessageRow corresponds to one row in the messages table. Content is stored
// verbatim (not truncated) and mirrored into messages_fts.
type MessageRow struct {
	Seq       int
	Role      string
	Timestamp time.Time
	Content   string
}

// CacheKey identifies one version of a session's source data. For
// file-backed sources it is the transcript file's (path, mtime, size); for
// sources without a per-session file the caller supplies a pseudo path and
// the session's UpdatedAt as Mtime.
type CacheKey struct {
	Path  string
	Mtime int64
	Size  int64
}

// ToolCallRow corresponds to one row in the tool_calls table.
type ToolCallRow struct {
	ToolCallID       string
	ToolName         string
	ToolType         string // 'function' | 'mcp' | 'skill' | 'agent'
	OperationName    string // default 'execute_tool'
	IsError          bool
	Timestamp        time.Time
	FilePath         string
	FileOp           string // 'read' | 'write' | 'edit' | ''
	FileLinesAdded   int
	FileLinesRemoved int
	FileContentSize  int
	ArgumentsJSON    string // populated only when EnsureSession is called with includeFullPayloads=true
	ResultJSON       string // populated only when EnsureSession is called with includeFullPayloads=true
}
