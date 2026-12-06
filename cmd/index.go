package cmd

import (
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/psacc/omnisess/internal/index"
	"github.com/psacc/omnisess/internal/model"
	"github.com/psacc/omnisess/internal/source"
	"github.com/psacc/omnisess/internal/source/claude"
)

var (
	flagIndexAll     bool
	flagIndexFull    bool
	flagIndexRebuild bool
)

var indexCmd = &cobra.Command{
	Use:   "index",
	Short: "Walk every session and ensure it is in the transcript index (SQLite cache)",
	Long: `omnisess index --all bulk-walks every registered source's sessions
(narrow with --tool) and ensures each is present in the transcript SQLite
cache, including the full text of every message. Unchanged sessions are
skipped without being re-parsed. Pass --full to also persist tool-call
arguments and result payloads (privacy-sensitive — see docs).

Query the result with 'omnisess sql'.
`,
	RunE: runIndex,
}

func init() {
	indexCmd.Flags().BoolVar(&flagIndexAll, "all", false, "Index every session of every registered (non-stub) source")
	indexCmd.Flags().BoolVar(&flagIndexFull, "full", false, "Capture arguments and result payloads (privacy-sensitive)")
	indexCmd.Flags().BoolVar(&flagIndexRebuild, "rebuild", false, "Drop existing rows for each session before re-indexing")
	rootCmd.AddCommand(indexCmd)
}

func runIndex(_ *cobra.Command, _ []string) error {
	return runIndexTo(os.Stderr)
}

// runIndexTo is the testable inner of runIndex. It writes progress to w.
func runIndexTo(w io.Writer) error {
	if !flagIndexAll {
		return fmt.Errorf("--all is required (other modes not implemented in PR1)")
	}

	idx, err := openDefaultIndex()
	if err != nil {
		return err
	}
	defer idx.Close()

	indexedCount := 0
	for _, s := range getSources() {
		indexedCount += indexSourceTo(w, s, idx, flagIndexFull, flagIndexRebuild)
	}
	fmt.Fprintf(w, "Done. Indexed %d session(s).\n", indexedCount)
	return nil
}

// indexSourceTo lists sessions from src and indexes each one. Returns the
// number of sessions successfully indexed. Warnings (List failures,
// per-session failures) go to w; the function does not return an error so
// progress continues across source boundaries.
func indexSourceTo(w io.Writer, src source.Source, idx index.Index, full, rebuild bool) int {
	sessions, err := src.List(source.ListOptions{})
	if err != nil {
		fmt.Fprintf(w, "warning: list %s: %v\n", src.Name(), err)
		return 0
	}
	count := 0
	for _, sess := range sessions {
		ok := indexOneSession(w, src, idx, sess, full, rebuild)
		if ok {
			count++
			if count%50 == 0 {
				fmt.Fprintf(w, "indexed %d sessions...\n", count)
			}
		}
	}
	return count
}

// indexOneSession runs the per-session pipeline: cache key → freshness check
// → Get → SessionFromModel → EnsureSessionKey. Returns true if the session is
// in the index afterwards (already fresh or newly written).
func indexOneSession(w io.Writer, src source.Source, idx index.Index, listed model.Session, full, rebuild bool) bool {
	key, ok := cacheKeyFor(src.Name(), listed)
	if !ok {
		return false
	}
	if !rebuild {
		if fresh, err := idx.IsFresh(listed.ID, key, full); err == nil && fresh {
			return true
		}
	}
	sess, err := src.Get(listed.ID)
	if err != nil || sess == nil {
		return false
	}
	if sess.Tool == "" {
		sess.Tool = src.Name()
	}
	if err := idx.EnsureSessionKey(key, listed.ID, full, rebuild, index.SessionFromModel(sess, providerName(src.Name()))); err != nil {
		fmt.Fprintf(w, "warning: index %s: %v\n", listed.QualifiedID(), err)
		return false
	}
	return true
}

// cacheKeyFor returns the index cache key for a listed session. Claude
// sessions are keyed on their transcript file, matching the lazy-populate
// path in `stats`; other sources (some backed by a shared SQLite database)
// are keyed on the UpdatedAt their List reports.
func cacheKeyFor(tool model.Tool, listed model.Session) (index.CacheKey, bool) {
	if tool != model.ToolClaude {
		return index.CacheKey{Path: listed.QualifiedID(), Mtime: listed.UpdatedAt.Unix()}, true
	}
	cf, err := claude.SessionFilePath(listed.ID)
	if err != nil || cf == "" {
		return index.CacheKey{}, false
	}
	key, err := index.FileKey(cf)
	return key, err == nil
}

// providerName maps a tool to the OTel gen_ai.provider.name stored in the
// index. Multi-model tools fall back to the tool name.
func providerName(tool model.Tool) string {
	switch tool {
	case model.ToolClaude:
		return "anthropic"
	case model.ToolCodex:
		return "openai"
	}
	return string(tool)
}

// openDefaultIndex resolves the index path (env + default) and Opens.
// Wrapped to a single helper so cmd/stats.go can share it without
// duplicating the env-resolution logic.
func openDefaultIndex() (index.Index, error) {
	path, err := index.DefaultPath()
	if err != nil {
		return nil, fmt.Errorf("resolve index path: %w", err)
	}
	idx, err := index.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open index at %s: %w", path, err)
	}
	return idx, nil
}
