package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/psacc/omnisess/internal/importer"
	"github.com/spf13/cobra"
)

var (
	importDir       string
	importSessionID string
	importForce     bool
	importDryRun    bool
)

var importCmd = &cobra.Command{
	Use:   "import <share-url|markdown-file>",
	Short: "Import a shared Claude conversation as a resumable Claude Code session",
	Long: `Import a published claude.ai share conversation into local Claude Code
storage (~/.claude/projects/<project>/<session-id>.jsonl) so it can be resumed
with "claude --resume <session-id>" and listed by omnisess.

The positional argument is either a https://claude.ai/share/<uuid> link or a
saved markdown copy of the rendered share page (for offline imports).`,
	Args: cobra.ExactArgs(1),
	RunE: runImport,
}

func init() {
	importCmd.Flags().StringVar(&importDir, "dir", ".", "Target project directory for the imported session")
	importCmd.Flags().StringVar(&importSessionID, "session-id", "", "Override session UUID (default: share UUID)")
	importCmd.Flags().BoolVar(&importForce, "force", false, "Overwrite an existing session file")
	importCmd.Flags().BoolVar(&importDryRun, "dry-run", false, "Parse and report without writing")
	rootCmd.AddCommand(importCmd)
}

func runImport(cmd *cobra.Command, args []string) error {
	opts := importer.Options{
		ProjectDir: importDir,
		SessionID:  importSessionID,
		Force:      importForce,
		DryRun:     importDryRun,
	}

	source := strings.TrimSpace(args[0])
	var (
		res importer.Result
		err error
	)
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		res, err = importer.ImportURL(cmd.Context(), source, opts)
	} else {
		res, err = importer.ImportFile(source, opts)
	}
	if err != nil {
		return fmt.Errorf("import failed: %w", err)
	}

	for _, w := range res.Warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	if flagJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		return enc.Encode(res)
	}

	verb := "Imported"
	if res.DryRun {
		verb = "Would import"
	}
	fmt.Printf("%s Claude session: claude:%s\n", verb, res.SessionID)
	fmt.Printf("  project:  %s\n", res.Project)
	fmt.Printf("  file:     %s\n", res.FilePath)
	fmt.Printf("  messages: %d\n", res.Messages)
	fmt.Printf("  started:  %s\n", res.StartedAt.Local().Format("2006-01-02 15:04"))
	fmt.Printf("  updated:  %s\n", res.UpdatedAt.Local().Format("2006-01-02 15:04"))
	if res.DryRun {
		fmt.Println("Dry run: nothing written.")
		return nil
	}
	fmt.Printf("Resume with: cd %q && claude --resume %s\n", res.Project, res.SessionID)
	return nil
}
