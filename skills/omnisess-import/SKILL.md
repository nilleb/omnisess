---
name: import
description: |
  Import a published claude.ai share conversation as a local, resumable Claude Code session.
  Use this skill when asked to import or move a shared Claude conversation into Claude Code,
  or to resume a conversation from a claude.ai/share link.
  Trigger phrases: "import share", "import claude share", "move this chat to claude code",
  "resume a shared conversation", "claude.ai/share".
license: MIT
allowed-tools: Bash
argument-hint: "<share-url|markdown-file> [--dir <path>] [--session-id <uuid>] [--force] [--dry-run] [--json]"
metadata:
  version: 0.13.0
---

# omnisess import

Import a claude.ai share link as a Claude Code session file under
`~/.claude/projects/<project>/<session-id>.jsonl` so it can be resumed.

## Usage

```bash
omnisess import <share-url|markdown-file> [--dir <path>] [--session-id <uuid>] [--force] [--dry-run]
```

## Instructions

1. Check that the `omnisess` binary is available:

```bash
if ! command -v omnisess &>/dev/null; then
  echo "omnisess not found. Install it with:"
  echo "  go install github.com/psacc/omnisess@latest"
  exit 1
fi
```

2. Ask which project directory the imported session should belong to when it is
   not obvious, then run the command passing through all arguments:

```bash
omnisess import "$@"
```

3. Report the session ID and the suggested `claude --resume` command printed by
   the tool.

## Examples

```bash
# Import into the current directory
omnisess import https://claude.ai/share/<uuid>

# Target a specific project directory
omnisess import https://claude.ai/share/<uuid> --dir ~/dev/my-project

# Parse a saved markdown copy of the share page (offline)
omnisess import saved-share.md --session-id <uuid>

# Preview without writing
omnisess import https://claude.ai/share/<uuid> --dry-run

# Machine-readable result
omnisess import https://claude.ai/share/<uuid> --json
```
