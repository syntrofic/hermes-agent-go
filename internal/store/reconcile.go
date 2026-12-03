package store

import (
	"database/sql"
	"fmt"
	"regexp"
	"strings"
)

var createTableRe = regexp.MustCompile(`(?is)CREATE TABLE IF NOT EXISTS\s+([A-Za-z_][A-Za-z0-9_]*)\s*\((.*)\)`)

// ReconcileColumns adds any SCHEMA_SQL columns missing from existing tables (historical
// shape catch-up). Index/trigger IF NOT EXISTS statements are applied by Open afterwards
// if we call this before indexes... Open already ran the full script; we ALTER then
// re-run index statements via execScript on a second pass? We only ADD columns here.
func ReconcileColumns(db *sql.DB) error {
	wanted := declaredColumns(schemaApplySQL)
	for table, cols := range wanted {
		if table == "messages_fts" || table == "messages_fts_trigram" || strings.HasSuffix(table, "_data") {
			continue
		}
		have, err := tableInfo(db, table)
		if err != nil {
			continue // table missing; CREATE IF NOT EXISTS already handled it
		}
		if len(have) == 0 {
			continue
		}
		for _, c := range cols {
			if _, ok := have[c.name]; ok {
				continue
			}
			stmt := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, c.name, c.typ)
			if c.def != "" {
				stmt += " " + c.def
			}
			if _, err := db.Exec(stmt); err != nil {
				return fmt.Errorf("add column %s.%s: %w", table, c.name, err)
			}
		}
	}
	return nil
}

type colDecl struct {
	name, typ, def string
}

func declaredColumns(ddl string) map[string][]colDecl {
	out := map[string][]colDecl{}
	// Split on CREATE TABLE to avoid regex greed across tables.
	parts := strings.Split(ddl, "CREATE TABLE IF NOT EXISTS")
	for _, p := range parts[1:] {
		p = strings.TrimSpace(p)
		nameEnd := strings.IndexByte(p, '(')
		if nameEnd < 0 {
			continue
		}
		name := strings.TrimSpace(p[:nameEnd])
		if name == "" {
			continue
		}
		// body until the matching close paren at depth 1 ending the table
		body, ok := tableBody(p[nameEnd:])
		if !ok {
			continue
		}
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ","))
			if line == "" || strings.HasPrefix(line, "--") {
				continue
			}
			up := strings.ToUpper(line)
			if strings.HasPrefix(up, "PRIMARY KEY") || strings.HasPrefix(up, "FOREIGN KEY") ||
				strings.HasPrefix(up, "UNIQUE") || strings.HasPrefix(up, "CHECK") ||
				strings.HasPrefix(up, "CONSTRAINT") {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			cname := fields[0]
			if cname == "PRIMARY" {
				continue
			}
			typ := fields[1]
			def := strings.TrimSpace(line[len(fields[0])+1+len(fields[1]):])
			// Keep DEFAULT / NOT NULL fragments that ALTER TABLE accepts.
			out[name] = append(out[name], colDecl{name: cname, typ: typ, def: def})
		}
	}
	return out
}

func tableBody(s string) (string, bool) {
	if !strings.HasPrefix(s, "(") {
		return "", false
	}
	depth := 0
	for i, ch := range s {
		switch ch {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return s[1:i], true
			}
		}
	}
	return "", false
}

func tableInfo(db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		have[name] = true
	}
	return have, rows.Err()
}
