package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/psacc/omnisess/internal/index"
)

var flagSQLSchema bool

var sqlCmd = &cobra.Command{
	Use:   "sql [query]",
	Short: "Run a read-only SQL query against the transcript index",
	Long: `omnisess sql runs one SQLite query against the transcript index built by
'omnisess index --all' and prints the rows (tab-separated, or --json for full
values). The query comes from the argument or, if absent, from stdin. The
database is opened read-only.

Main relations (see --schema for the full DDL):
  sessions       view: id, tool, project, branch, title, model, started_at, updated_at, ...
  messages       conversation_id, seq, role, ts (unix seconds), content (verbatim)
  messages_fts   FTS5 index over messages.content (join on rowid)
  tool_calls     conversation_id, tool_name, is_error, file_path, arguments_json, result_json, ...

Examples:
  omnisess sql "SELECT tool, count(*) FROM sessions GROUP BY tool"
  omnisess sql "SELECT s.tool, s.id, snippet(messages_fts, 0, '[', ']', '…', 12)
                  FROM messages_fts JOIN messages m ON m.rowid = messages_fts.rowid
                  JOIN sessions s ON s.id = m.conversation_id
                 WHERE messages_fts MATCH 'docker AND compose' ORDER BY rank LIMIT 20"
`,
	Args:         cobra.MaximumNArgs(1),
	SilenceUsage: true,
	RunE:         runSQL,
}

func init() {
	sqlCmd.Flags().BoolVar(&flagSQLSchema, "schema", false, "Print the index schema (DDL) instead of running a query")
	rootCmd.AddCommand(sqlCmd)
}

func runSQL(_ *cobra.Command, args []string) error {
	return runSQLTo(os.Stdout, os.Stdin, args)
}

// runSQLTo is the testable inner of runSQL.
func runSQLTo(w io.Writer, r io.Reader, args []string) error {
	q, err := sqlQuery(r, args)
	if err != nil {
		return err
	}
	path, err := index.DefaultPath()
	if err != nil {
		return fmt.Errorf("resolve index path: %w", err)
	}
	cols, rows, err := index.QueryReadOnly(path, q)
	if err != nil {
		return err
	}
	switch {
	case flagSQLSchema:
		for _, row := range rows {
			fmt.Fprintf(w, "%v;\n\n", row[0])
		}
	case flagJSON:
		objs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			obj := make(map[string]any, len(cols))
			for i, c := range cols {
				obj[c] = row[i]
			}
			objs = append(objs, obj)
		}
		return writeJSON(w, objs)
	default:
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, strings.Join(cols, "\t"))
		for _, row := range rows {
			cells := make([]string, len(row))
			for i, v := range row {
				cells[i] = sqlCell(v)
			}
			fmt.Fprintln(tw, strings.Join(cells, "\t"))
		}
		return tw.Flush()
	}
	return nil
}

// sqlQuery picks the query: --schema, then the argument, then stdin.
func sqlQuery(r io.Reader, args []string) (string, error) {
	if flagSQLSchema {
		return index.SchemaQuery, nil
	}
	if len(args) == 1 {
		return args[0], nil
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return "", fmt.Errorf("read query from stdin: %w", err)
	}
	if strings.TrimSpace(string(b)) == "" {
		return "", errors.New("empty query: pass it as an argument or on stdin")
	}
	return string(b), nil
}

// sqlCell renders one value on a single line for the tab-separated output.
func sqlCell(v any) string {
	if v == nil {
		return "NULL"
	}
	return strings.NewReplacer("\r\n", " ⏎ ", "\n", " ⏎ ", "\t", " ").Replace(fmt.Sprint(v))
}
