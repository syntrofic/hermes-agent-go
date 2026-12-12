package store

import (
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var pageRecoveryKinds = []string{"sessions", "messages", "session_model_usage"}

func readLostRows(src *sql.DB, tables []string, fn func(string, any, []any) error) error {
	for _, table := range tables {
		cols, err := recoveryColumns(src, table)
		if err != nil {
			return err
		}
		if len(cols) < 4 || !slices.Equal(cols[:3], []string{"rootpgno", "pgno", "nfield"}) {
			continue
		}
		rows, err := src.Query(`SELECT * FROM "` + strings.ReplaceAll(table, `"`, `""`) + `"`)
		if err != nil {
			return err
		}
		values := make([]any, len(cols))
		refs := make([]any, len(cols))
		for i := range values {
			refs[i] = &values[i]
		}
		for rows.Next() {
			if err = rows.Scan(refs...); err != nil {
				rows.Close()
				return err
			}
			n := int(importedInteger(values[2], 0))
			if n < 0 || n > len(values)-4 {
				n = 0
			}
			cells := values[4 : 4+n]
			if err = fn(lostTable(cells), values[3], cells); err != nil {
				rows.Close()
				return err
			}
		}
		if err = rows.Err(); err != nil {
			return err
		}
	}
	return nil
}

func lostInsert(tx *sql.Tx, kind string, values map[string]any) (bool, error) {
	cols := slices.Sorted(maps.Keys(values))
	args := make([]any, len(cols))
	for i, name := range cols {
		args[i] = values[name]
	}
	res, err := tx.Exec("INSERT OR IGNORE INTO "+kind+"("+strings.Join(cols, ",")+") VALUES("+placeholders(len(cols))+")", args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func copyRecoveredTables(src *sql.DB, dst *DB) (map[string]int64, error) {
	counts := map[string]int64{}
	for _, table := range append(slices.Clone(recoveryTables[:7]), "delivery_obligations") {
		have, err := recoveryColumns(src, table)
		if err != nil {
			return nil, err
		}
		if len(have) == 0 {
			continue
		}
		dest, err := recoveryColumns(dst.SQL, table)
		if err != nil {
			return nil, err
		}
		cols := slices.DeleteFunc(dest, func(c string) bool { return !slices.Contains(have, c) })
		if len(cols) == 0 {
			continue
		}
		rows, err := src.Query("SELECT " + strings.Join(cols, ",") + " FROM " + table)
		if err != nil {
			return nil, err
		}
		counts[table] = 0
		err = dst.withWrite(func(tx *sql.Tx) error {
			stmt, err := tx.Prepare("INSERT OR IGNORE INTO " + table + "(" + strings.Join(cols, ",") + ") VALUES(" + placeholders(len(cols)) + ")")
			if err != nil {
				return err
			}
			defer stmt.Close()
			values := make([]any, len(cols))
			refs := make([]any, len(cols))
			for i := range values {
				refs[i] = &values[i]
			}
			for rows.Next() {
				if err = rows.Scan(refs...); err != nil {
					return err
				}
				result, err := stmt.Exec(values...)
				if err != nil {
					return err
				}
				n, err := result.RowsAffected()
				if err != nil {
					return err
				}
				counts[table] += n
			}
			return rows.Err()
		})
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return counts, nil
}

func mapPageRows(src *sql.DB, dst *DB) (recoveryFields, error) {
	direct, err := copyRecoveredTables(src, dst)
	if err != nil {
		return nil, err
	}
	tables := []string{}
	rows, err := src.Query("SELECT name FROM sqlite_master WHERE type='table' AND name LIKE 'lost_and_found%'")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			rows.Close()
			return nil, err
		}
		tables = append(tables, name)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	evidence := map[string]*lostEvidence{}
	for _, kind := range pageRecoveryKinds {
		evidence[kind], err = gatherEvidence(dst.SQL, kind)
		if err != nil {
			return nil, err
		}
	}
	var unmatched, conflicts, byLayout, unknown, legacy int64
	err = readLostRows(src, tables, func(kind string, _ any, cells []any) error {
		if kind == "" {
			unmatched++
		} else {
			evidence[kind].add(cells)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	layouts := map[string]map[int][]string{}
	inferred := map[string]map[string][]any{}
	for _, kind := range pageRecoveryKinds {
		layouts[kind] = evidence[kind].inferLayouts()
		for width, names := range layouts[kind] {
			converted := make([]any, len(names))
			for i, name := range names {
				if name != "" {
					converted[i] = name
				}
			}
			if inferred[kind] == nil {
				inferred[kind] = map[string][]any{}
			}
			inferred[kind][strconv.Itoa(width)] = converted
		}
	}
	counts := map[string]int64{"sessions": 0, "messages": 0, "session_model_usage": 0}
	widths := map[string][]int{}
	err = dst.withWrite(func(tx *sql.Tx) error {
		return readLostRows(src, tables, func(kind string, rowid any, cells []any) error {
			if kind == "" {
				return nil
			}
			names, recognized := layouts[kind][len(cells)]
			e := evidence[kind]
			minimal := !recognized && kind == "sessions" && len(cells) == 14
			values := maps.Clone(e.required)
			if minimal {
				values["id"], values["source"], values["started_at"] = cells[0], "recovered", 0
				if lostSourceIndex(cells) == 1 {
					values["source"] = cells[1]
				}
				for _, v := range cells {
					if lostEpoch(v) {
						values["started_at"] = v
						break
					}
				}
				values["title"] = "[best-effort recovered] legacy session row (layout unknown)"
			} else {
				if !recognized {
					unknown++
					if !slices.Contains(widths[kind], len(cells)) {
						widths[kind] = append(widths[kind], len(cells))
					}
					names = e.columns
					if kind == "sessions" && lostSourceIndex(cells) == 1 {
						names = slices.Concat(names[:1], names[3:], names[1:3])
					}
				}
				for i, name := range names {
					if name == "" || e.types[name] == "" || i >= len(cells) || cells[i] == nil {
						continue
					}
					values[name] = cells[i]
				}
				if kind == "messages" {
					values["id"] = rowid
				}
			}
			inserted, err := lostInsert(tx, kind, values)
			if err != nil {
				var code interface{ Code() int }
				if !errors.As(err, &code) || code.Code()&255 != 19 {
					return err
				}
				unmatched++
			} else if inserted {
				counts[kind]++
				if recognized {
					byLayout++
				}
				if minimal {
					legacy++
				}
			} else {
				conflicts++
			}
			return nil
		})
	})
	return recoveryFields{"direct_table_rows": direct, "mapped": counts, "legacy_minimal_sessions": legacy, "mapped_by_layout": byLayout,
		"unrecognized_layout_rows": unknown, "unrecognized_layout_widths": widths, "inferred_layouts": inferred, "unmapped_rows": unmatched,
		"insert_conflicts": conflicts, "lost_and_found_tables": tables}, err
}

func recoveredParents(db *DB) (map[string]int64, error) {
	counts := map[string]int64{"sessions_stubbed": 0, "messages_retained": 0, "usage_rows_retained": 0}
	err := db.withWrite(func(tx *sql.Tx) error {
		rows, err := tx.Query(`WITH orphan(id) AS (
          SELECT session_id FROM messages UNION SELECT session_id FROM session_model_usage
        ) SELECT o.id,coalesce(min(m.timestamp),0),count(m.id) FROM orphan o
          LEFT JOIN messages m ON m.session_id=o.id WHERE NOT EXISTS(SELECT 1 FROM sessions s WHERE s.id=o.id)
          GROUP BY o.id ORDER BY o.id`)
		if err != nil {
			return err
		}
		type stub struct {
			id string
			at float64
			n  int64
		}
		var parents []stub
		for rows.Next() {
			var item stub
			if err = rows.Scan(&item.id, &item.at, &item.n); err != nil {
				rows.Close()
				return err
			}
			parents = append(parents, item)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		counter := 0
		for _, item := range parents {
			for {
				counter++
				title := fmt.Sprintf("[best-effort recovered %d] session metadata was unreadable", counter)
				var busy bool
				if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sessions WHERE title=?)", title).Scan(&busy); err != nil {
					return err
				}
				if busy {
					continue
				}
				if _, err = tx.Exec("INSERT INTO sessions(id,source,started_at,title,message_count) VALUES(?,'recovered',?,?,?)", item.id, item.at, title, item.n); err != nil {
					return err
				}
				break
			}
			counts["sessions_stubbed"]++
			counts["messages_retained"] += item.n
		}
		var n int64
		if err = tx.QueryRow("SELECT COUNT(*) FROM session_model_usage").Scan(&n); err != nil {
			return err
		}
		counts["usage_rows_retained"] = n
		_, err = tx.Exec(`UPDATE sessions SET parent_session_id=NULL WHERE parent_session_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM sessions p WHERE p.id=sessions.parent_session_id);
            UPDATE sessions SET system_prompt_hash=NULL WHERE system_prompt_hash IS NOT NULL AND NOT EXISTS(SELECT 1 FROM system_prompts WHERE hash=sessions.system_prompt_hash);
            UPDATE sessions SET tool_names=NULL WHERE length(tool_names)=64 AND NOT EXISTS(SELECT 1 FROM system_prompts WHERE hash=sessions.tool_names);`)
		return err
	})
	return counts, err
}

func verifyPageMapping(db *DB, report, verification recoveryFields) error {
	warnings := append(verification["warnings"].([]string), "BEST-EFFORT page-level salvage: the source table schemas were unreadable, so rows were rebuilt from raw pages and mapped heuristically. Review every count before trusting this output.")
	if report["sqlite3_cli"].(recoveryFields)["header_zeroed"] == true {
		warnings = append(warnings, "header salvage: SQLite refused the source outright (page-1 header damaged, 'file is not a database'); the header of the private snapshot copy was zeroed so .recover could walk the surviving pages. Rows written only to a -wal after the last checkpoint are not included.")
	}
	verification["warnings"], verification["complete"], verification["loss_detected"] = warnings, false, true
	problems := verification["errors"].([]string)
	for _, pair := range [][3]string{{"sessions", "started_at", " WHERE coalesce(title,'') NOT LIKE '[best-effort recovered%'"}, {"messages", "timestamp", ""}} {
		var n, bad int64
		if err := db.SQL.QueryRow("SELECT count(*),count(*) FILTER(WHERE "+pair[1]+" IS NULL OR "+pair[1]+" < 1000000000) FROM "+pair[0]+pair[2]).Scan(&n, &bad); err != nil {
			return err
		}
		if n > 0 && bad == n {
			problems = append(problems, fmt.Sprintf("%s.%s is implausible in all %d salvaged row(s) (NULL or before 2001-09): the source's physical column order did not match the destination template, so cells were mapped onto the wrong columns", pair[0], pair[1], n))
		}
	}
	mapping := report["lost_and_found"].(recoveryFields)
	if guessed := mapping["unrecognized_layout_rows"].(int64); guessed > 0 {
		var summary []string
		widths := mapping["unrecognized_layout_widths"].(map[string][]int)
		for _, kind := range slices.Sorted(maps.Keys(widths)) {
			var values []string
			for _, n := range slices.Sorted(slices.Values(widths[kind])) {
				values = append(values, strconv.Itoa(n))
			}
			summary = append(summary, kind+" rows with "+strings.Join(values, "/")+" fields")
		}
		problems = append(problems, fmt.Sprintf("%d salvaged row(s) matched no known physical column layout and were mapped positionally (%s); their fields may be shifted. Inspect those sessions before trusting them.", guessed, strings.Join(summary, ", ")))
	}
	verification["errors"], verification["healthy"] = problems, len(problems) == 0
	return nil
}
