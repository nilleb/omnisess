package index

import (
	"database/sql"
	"fmt"
	"os"
)

// SchemaQuery lists the DDL of every user-facing table, view and trigger,
// hiding the FTS5 shadow tables (messages_fts_data, _idx, …).
const SchemaQuery = `SELECT sql FROM sqlite_master
 WHERE sql IS NOT NULL
   AND name NOT LIKE 'messages_fts_%'
   AND name NOT LIKE 'sqlite_%'
 ORDER BY CASE type WHEN 'table' THEN 0 WHEN 'view' THEN 1 WHEN 'index' THEN 2 ELSE 3 END, rowid`

// QueryReadOnly runs q against the index at path and returns the column
// names and rows. The database is opened read-only with query_only set, so
// a statement that writes fails instead of mutating the cache. []byte
// values are returned as strings; everything else as the driver scans it.
func QueryReadOnly(path, q string) ([]string, [][]any, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, nil, fmt.Errorf("no index at %s (run `omnisess index --all` first): %w", path, err)
	}
	// As in Open, sql.Open cannot fail for a registered driver; connection
	// errors surface on Query.
	db, _ := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)")
	defer db.Close()

	rows, err := db.Query(q)
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	var out [][]any
	for err == nil && rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err = rows.Scan(ptrs...); err == nil {
			for i, v := range vals {
				if b, ok := v.([]byte); ok {
					vals[i] = string(b)
				}
			}
			out = append(out, vals)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		return nil, nil, fmt.Errorf("query: %w", err)
	}
	return cols, out, nil
}
