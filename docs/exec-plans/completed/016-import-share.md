# 015 — Import a Shared Claude Conversation

**Status:** Completed
**Created:** 2026-12-20
**Scope:** Medium (~1 day)

---

## Problem Statement

Claude Code can only resume sessions that exist as local JSONL files under
`~/.claude/projects/<encoded-project>/<session-id>.jsonl`. Conversations from
claude.ai / Claude Desktop chat that were published as a share link
(`https://claude.ai/share/<uuid>`) are not stored locally, so there is no way
to continue them in Claude Code or find them with `omnisess`.

We want a first-class `omnisess import` command that turns a share link into a
local, resumable Claude Code session.

## CLI UX

```
omnisess import <share-url|markdown-file> [--dir <path>] [--session-id <uuid>] [--force] [--dry-run]
```

- Positional argument: a `https://claude.ai/share/<uuid>` link, or a saved
  markdown copy of the rendered share page (useful offline / reproducible).
- `--dir` (default `.`): project directory the imported session belongs to.
  Resolved to an absolute path and encoded the same way Claude Code encodes
  `~/.claude/projects/<dir>` (swaps `/` and `.` for `-`).
- `--session-id`: override the session UUID (default: the share UUID, so
  re-importing is idempotent and discoverable).
- `--force`: overwrite an existing session file.
- `--dry-run`: parse + validate + report, write nothing.

Output is human-readable by default and JSON with the persistent `--json` flag.

## Fetching

claude.ai share pages are behind Cloudflare and render client-side. Plain HTTP
requests get a shell page with no transcript. We fetch the rendered markdown
through the public reader proxy `https://r.jina.ai/<share-url>` (no API key).
The base can be overridden with `OMNISESS_SHARE_READER` for self-hosted readers
or tests. A local markdown file argument bypasses the network entirely.

## Parsing

The rendered page is markdown with message blocks:

```
### <author> said: <snippet>

<full body>

Dec 19, 11:45 AM
```

- `said` → `user`, `responded` → `assistant`.
- The full body is authoritative (the heading snippet is truncated/markdown
  escaped). When the body is empty (short messages) fall back to the snippet.
- Trailing timestamp lines may be duplicated (`Dec 19, 12:13 PM Dec 19, 12:13 PM`).
  Parse the first token.
- Explicit dates (`Dec 19, 11:45 AM`) get the current year, rolling back a year
  if that lands in the future. Time-only stamps (`1:48 AM`) inherit the previous
  message's date and roll to the next day when the wall clock goes backwards.
- Missing timestamps (some early share entries have none) are forward/backward
  filled from the nearest known timestamp.
- Unavailable assistant replies (`This response didn't load.`) are skipped with
  a warning.
- Consecutive same-role messages are merged (`\n\n`) so the transcript stays
  valid alternating user/assistant turns for Claude Code resume.

## Writing

Writes one JSONL file atomically (`CreateTemp` + `Rename`, 0600) to:

```
~/.claude/projects/<encoded-dir>/<session-id>.jsonl
```

Each line is a minimal Claude Code session entry: `type` (`user`/`assistant`),
`message` (`role` + string content for user, array of `text` blocks for
assistant), `uuid`, `parentUuid` chain, `timestamp` (RFC3339 ms UTC),
`sessionId`, `cwd`, `isSidechain: false`, `userType: "external"`.

No changes to `~/.claude/history.jsonl` — omnisess already lists session files
that are missing from the history index, and `claude --resume <id>` resolves
from the project directory. The command only creates a new session file; it
never edits existing source data (unless `--force` explicitly overwrites the
same imported session file).

## Invariant Update

`CLAUDE.md` invariant 7 ("All local data is READ-ONLY") gains a narrow
exception: the `import` command writes a brand-new Claude Code session file
into `~/.claude/projects/`. Everything else remains read-only.

## Packages

- `internal/importer/share.go` — URL validation, reader-proxy fetch, share
  markdown parser, timestamp resolution, message normalization.
- `internal/importer/claude.go` — project-dir encoding and Claude Code JSONL
  writer.
- `internal/importer/import.go` — orchestration (`ImportURL`, `ImportFile`,
  `ImportMarkdown`) and `Result` type.
- `cmd/import.go` — Cobra subcommand wiring only.

## Tests

`make check`, `make cover-check` (100% per-package), and `make redaction-check` pass.

- `internal/importer/share_test.go` — table-driven parser tests with a fixture
  covering: snippet/body dedupe, empty body fallback, duplicated timestamps,
  time-only rollovers, missing timestamps, unloaded response skip, same-role
  merging, invalid/no-message input, URL validation.
- `internal/importer/claude_test.go` — project dir encoding, write path/perms,
  refuse overwrite unless force, dry-run, JSONL line structure.
- `internal/importer/import_test.go` — fetch through `httptest` reader,
  `ImportFile`, session ID override/validation.
- `cmd/import_test.go` — run command against fixture markdown in jailed HOME;
  verify file lands under `~/.claude/projects/` and is readable by the claude
  source.

## Decisions

- **One-way door (escalated to user, pre-approved by feature request):** adds a
  new CLI subcommand and flags (`import`, `--dir`, `--session-id`, `--force`,
  `--dry-run`) and the narrow write exception to invariant 7. The user asked
  for this command explicitly.
- **Reader proxy:** `r.jina.ai` is used because claude.ai blocks direct HTTP
  with Cloudflare. Overridable via env var; local markdown file argument is
  the offline path.
- **No new Go dependencies:** UUIDv4 generation uses `crypto/rand`.
