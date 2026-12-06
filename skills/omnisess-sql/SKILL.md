---
name: sql
description: |
  Query the full history of past AI coding sessions (Claude Code, Codex,
  Copilot, Cursor, OpenCode, pi) with read-only SQL and full-text search over
  the omnisess transcript index. Use it as long-term memory: before solving a
  problem, look up how it was solved, discussed or attempted in earlier
  sessions, which files they touched and which commands failed.
  Trigger phrases: "how did we fix X last time", "have I done this before",
  "find the session where", "query my sessions", "sql over sessions",
  "search past sessions", "what did the agents do in project Y".
license: MIT
allowed-tools: Bash
argument-hint: "\"<SELECT …>\" | --schema"
metadata:
  version: 0.13.0
---

# omnisess sql

Read-only SQLite over every indexed session. Raw messages are stored
verbatim, so you can search for exact wording rather than relying on
summaries.

## Instructions

1. Check that the `omnisess` binary is available:

```bash
if ! command -v omnisess &>/dev/null; then
  echo "omnisess not found. Install it with:"
  echo "  go install github.com/psacc/omnisess@latest"
  exit 1
fi
```

2. Refresh the index (incremental: unchanged sessions are skipped):

```bash
omnisess index --all
```

3. Run the query, passing through all arguments:

```bash
omnisess sql "$@"
```

Use `--json` for untruncated, machine-readable rows. Long queries can be
piped on stdin.

## Schema

Run `omnisess sql --schema` for the full DDL. The relations you need:

| Relation | Columns |
|---|---|
| `sessions` (view) | `id`, `tool`, `project`, `branch`, `title`, `model`, `started_at`, `updated_at` (UTC text), `tool_call_count`, `error_count` |
| `messages` | `conversation_id`, `seq`, `role` (user/assistant/tool/system), `ts` (unix seconds), `content` |
| `messages_fts` | FTS5 over `messages.content`; join with `messages_fts.rowid = messages.rowid` |
| `tool_calls` | `conversation_id`, `tool_name`, `tool_type`, `is_error`, `ts`, `file_path`, `file_op`, `arguments_json`/`result_json` (only with `index --full`) |

`sessions.id` = `messages.conversation_id` = `tool_calls.conversation_id`.
Show a session with `omnisess show <tool>:<id>`.

## Examples

```bash
# Ranked full-text search with context
omnisess sql "SELECT s.tool, s.id, s.project, s.updated_at,
                     snippet(messages_fts, 0, '[', ']', '…', 15) AS hit
                FROM messages_fts
                JOIN messages m ON m.rowid = messages_fts.rowid
                JOIN sessions s ON s.id = m.conversation_id
               WHERE messages_fts MATCH 'terraform AND state'
               ORDER BY rank LIMIT 20"

# Read a whole conversation in order
omnisess sql --json "SELECT role, content FROM messages
                      WHERE conversation_id = '<id>' ORDER BY seq"

# Sessions per tool and project in the last 30 days
omnisess sql "SELECT tool, project, count(*) n FROM sessions
               WHERE updated_at >= datetime('now', '-30 days')
               GROUP BY 1, 2 ORDER BY n DESC"

# Files most often edited in a project
omnisess sql "SELECT t.file_path, count(*) n FROM tool_calls t
                JOIN sessions s ON s.id = t.conversation_id
               WHERE t.file_op = 'edit' AND s.project LIKE '%my-app%'
               GROUP BY 1 ORDER BY n DESC LIMIT 15"
```

FTS5 syntax: `"exact phrase"`, `a AND b`, `a OR b`, `prefix*`, `NEAR(a b, 5)`.
Hyphens and colons are operators; quote such terms (`'"pg-dump"'`).
