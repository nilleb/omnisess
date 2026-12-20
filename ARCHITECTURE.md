# Architecture

> Entry point: [`CLAUDE.md`](CLAUDE.md) — project overview, dev process, conventions.
> Design decisions: [`docs/design-docs/`](docs/design-docs/index.md) | Exec plans: [`docs/exec-plans/`](docs/exec-plans/)

## Data Flow

```
Local filesystem (~/.claude/, ~/.cursor/, ~/.codex/, ~/.copilot/,
                   ~/.local/share/opencode/, ~/.pi/agent/sessions/
                  + darwin only: ~/Library/Application Support/Code/User/workspaceStorage/)
        │
        ▼
  internal/source/*     (per-tool parsers, implement Source interface)
        │
        ▼
  internal/model/       (unified Session, Message types)
        │
        ▼
  cmd/*                 (Cobra commands: list, search, show, active, digest, index, stats, ps, tui, skills audit, version)
        │
        ▼
  internal/output/      (table, JSON, or axi rendering)
```

## Package Map

- **cmd/root.go** — Cobra root command. Global flags: `--json`, `--axi`, `--tool`, `--since`, `--date`, `--limit`, `--project`, `--exclude-project` (also `OMNISESS_EXCLUDE_PROJECTS` env var). `--axi` (or `OMNISESS_AXI` env var) selects agent-ergonomic output for `list`/`active`; `getFormat()` gives `--axi` precedence over `--json`. Initializes source registry.
- **cmd/list.go** — Aggregates `Source.List()` from all sources, sorts by `UpdatedAt` desc, renders table.
- **cmd/search.go** — Calls `Source.Search()` in parallel via errgroup, merges results, renders with snippets.
- **cmd/show.go** — Parses `tool:id` argument, calls `Source.Get()`, renders full conversation.
- **cmd/active.go** — Calls `Source.List()` with `Active: true` filter.
- **cmd/import.go** — `omnisess import <share-url|markdown-file>`: imports a published claude.ai share as a resumable Claude Code session under `~/.claude/projects/<project>/<uuid>.jsonl` (`--dir`, `--session-id`, `--force`, `--dry-run`).
- **cmd/digest.go** — `omnisess digest`: prints sessions for a calendar day with full Q&A as Obsidian-compatible markdown. Rune-safe truncation, `$HOME` → `~` substitution. Per-session `Source.Get` full-parse fanned out under errgroup with `min(NumCPU, 16)` concurrency (#54).
- **cmd/index.go** — `omnisess index --all`: bulk-walks Claude sessions and lazy-populates the transcript SQLite cache. Flags: `--full` (capture payloads), `--rebuild` (drop existing).
- **cmd/stats.go** — `omnisess stats`: per-session detail (`--session <id>`) or window aggregate (`--window 7d`); JSON output via `--json`. Reads from the index, lazy-populates on cache miss.
- **cmd/ps.go** — `omnisess ps`: merged ancestor tree of live Claude sessions (macOS only). Renders text tree or JSON via `--json`.
- **cmd/tui.go** — Interactive terminal UI for browsing sessions.
- **cmd/version.go** — `omnisess version` / `omnisess --version`: prints the installed module version.
- **cmd/skills.go** — `omnisess skills` parent command (groups skills sub-commands).
- **cmd/skills_audit.go** — `omnisess skills audit`: classifies Claude Code skills by usage (Keep / Borderline / Archive). See `docs/skills-audit.md`.
- **internal/model/session.go** — Pure data types. No dependencies.
- **internal/source/source.go** — `Source` interface: `Name()`, `List()`, `Get()`, `Search()`.
- **internal/source/registry.go** — Global source registry. Sources self-register via `init()`.
- **internal/source/claude/** — Parses `~/.claude/history.jsonl` + session JSONL files. Per-session peek work (file lookup, mtime stat, header peek for branch+model, active probe) inside `List` fanned out under errgroup with `min(NumCPU, 16)` concurrency. `pgrep` "is claude running" probe cached once per `List` call (#54).
- **internal/source/cursor/** — Reads `ai-tracking.db` for metadata, `agent-transcripts/*.txt` for content.
- **internal/source/codex/** — Parses `~/.codex/history.jsonl` + session JSONL files.
- **internal/source/copilot/** — Parses `~/.copilot/session-state/<uuid>/{events.jsonl,vscode.metadata.json}` for GitHub Copilot CLI sessions.
- **internal/source/opencode/** — Reads OpenCode's SQLite database (`<XDG_DATA_HOME>/opencode/opencode.db`) read-only, preferring the v2 `session_v2`/`session_message` schema and falling back to legacy `session`/`message`/`part`.
- **internal/source/pi/** — Parses pi JSONL transcripts under `~/.pi/agent/sessions/<encoded-cwd>/<timestamp>_<id>.jsonl` (header + append-only entries). `List` peeks at most 200 lines per file.
- **internal/source/gemini/** — Stub. Returns empty results.
- **internal/index/** — SQLite transcript cache. `Index` interface (`EnsureSession`, `QuerySession`, `QueryWindow`), OTel GenAI-aligned schema, `(mtime, size, has_full_payloads)` invalidation key, one transaction per session. Source-agnostic — converts via `SessionFromModel(*model.Session, providerName)`.
- **internal/importer/** — Share-link validation, reader-proxy fetch (`r.jina.ai`, override `OMNISESS_SHARE_READER`), share markdown parser, and Claude Code JSONL writer for `import`. The only package that writes to local Claude data.
- **internal/detect/process.go** — `IsProcessRunning(name)` and `IsFileRecentlyModified(path, threshold)`. Since #74 this is the *fallback* activeness heuristic only (Cursor/Copilot, and Claude/Codex when `procsnap` is unavailable).
- **internal/procsnap/** — Live-process correlation for Claude and Codex sessions (macOS only). `Enumerate()` scans `~/.claude/sessions/<PID>.json` for Claude (filters alive PIDs) and, for Codex, maps `codex` processes to the rollout JSONLs they hold open via one `lsof` call, parsing each rollout's `session_meta` first line. Walks ancestors via `ps`. Returns `ErrUnsupported` off darwin. `Cached()` memoizes one snapshot per CLI run — the single authority for "active" that the claude/codex sources, `active`, `list`, and `ps` all share (#74).
- **cmd/index.go** — `omnisess index --all`: walks every source, skips sessions whose cache key is unchanged (`Index.IsFresh`), writes the rest via `EnsureSessionKey`.
- **cmd/sql.go** — `omnisess sql`: runs one read-only query (`index.QueryReadOnly`) and renders TSV or JSON.
- **internal/index/** — SQLite transcript cache: `session_metadata` + `tool_calls` (OTel GenAI naming), `messages` + `messages_fts` (FTS5, trigger-synced), `sessions` view. Schema v2 migration wipes v1 rows (derived cache).
- **internal/output/render.go** — `RenderSessions()` / `RenderSession()` / `RenderSearchResults()` dispatched by `Format` (`FormatTable`, `FormatJSON`, `FormatAxi`).
- **internal/output/axi.go** — `FormatAxi` renderer: projects sessions into a minimal 5-field schema (`tool`, `id`, `project`, `status`, `updated`) wrapped in a pre-computed aggregate (total/active/per-status/per-tool counts) plus next-step command hints, emitted as compact HTML-unescaped JSON. Used only by `list`/`active` (`RenderSessions`); `RenderSession`/`RenderSearchResults` fall through to the indented `--json` shape.
- **~~internal/search/search.go~~** — Planned, not yet implemented. Search currently lives in `cmd/search.go`.

## Invariants

- Source packages never import each other.
- `cmd/` never accesses filesystem directly — always through source interface or a dedicated internal package.
- `cmd/` never accesses filesystem directly — always through source interface or a dedicated internal package.
- Local data is read-only, except `omnisess import`, which creates a new Claude Code session file under `~/.claude/projects/`.
- `internal/model/` has zero imports from other internal packages.
- All timestamps are `time.Time` in UTC internally, formatted to local time only in output.
