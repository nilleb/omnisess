# 015 — SQL-queryable session history

## Goal

Make every source's session history queryable by agents with read-only SQL
and full-text search, storing raw messages rather than condensed memories.

## Changes

- [x] Schema v2: `tool`/`project`/`branch`/`title` columns, `messages` table,
      `messages_fts` (FTS5 external content, trigger-synced), `sessions` view.
      Migration wipes v1 rows so they are re-indexed with messages.
- [x] `Index.IsFresh` + `EnsureSessionKey`: caller-supplied cache key so
      non-file sources (OpenCode, Copilot) can be cached on `UpdatedAt`;
      `index --all` checks freshness before the expensive `Get`.
- [x] `index --all` walks every source (honours `--tool`).
- [x] `SessionFromModel` stores message text and synthesizes tool-call IDs
      for sources without them (PK collisions dropped all but one call).
- [x] `omnisess sql [query]` (arg or stdin, `--schema`, `--json`), opened
      `mode=ro` + `query_only`.
- [x] Skill + slash command `omnisess:sql`, README, ARCHITECTURE.

## Follow-ups

- Route `search` through `messages_fts` when the index is fresh.
- Parallelize `Get` in `index --all` (first run on a large corpus is ~1 min).
- Codex/Copilot parsers don't emit tool calls, so `tool_calls` is empty for them.
