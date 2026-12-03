package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/logs"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	Register("sessions", cmdSessionsDefault)
	Register("sessions list", cmdSessionsList)
	Register("sessions export", cmdSessionsExport)
	Register("insights", cmdInsights)
	Register("logs", cmdLogs)
}

func cmdSessionsDefault(c *Ctx) int {
	// Bare `hermes sessions`: browse on a TTY, else list.
	if isTTY(os.Stdin) && isTTY(os.Stdout) {
		fmt.Fprintln(c.Stderr, "hermes sessions browse: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	return cmdSessionsList(c)
}

func isTTY(f *os.File) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

func cmdSessionsList(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprint(c.Stdout, "No sessions found.\n")
		return 0
	}
	db, err := store.Open(path)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Could not open your session history database. Run: hermes sessions repair to fix it (a backup is made first).\nDetails: %v\n", err)
		return 1
	}
	defer db.Close()
	opts := store.ListOpts{
		Source:    strArg(c, "source"),
		All:       boolArg(c, "all"),
		Limit:     intArg(c, "limit", 20),
		Workspace: strArg(c, "workspace"),
		Now:       time.Now(),
	}
	entries, truncated, err := db.ListRich(opts)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, store.FormatList(entries, truncated, opts.Limit, opts.Workspace, opts.Now))
	return 0
}

func cmdSessionsExport(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprint(c.Stdout, "No sessions found.\n")
		return 0
	}
	format := strArg(c, "format")
	if format == "" {
		format = "jsonl"
	}
	output, _ := c.Args["output"].(string)
	if format == "jsonl" && output == "" {
		fmt.Fprintln(c.Stdout, "JSONL export requires an output path (use - for stdout).")
		return 1
	}
	if format != "jsonl" && format != "md" && format != "qmd" {
		fmt.Fprintf(c.Stderr, "hermes sessions export --format %s: not implemented yet in hermes-agent-go (see PARITY.md)\n", format)
		return 70
	}
	if format == "md" || format == "qmd" {
		return cmdSessionsExportMarkdown(c, path, format, output)
	}
	db, err := store.Open(path)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Could not open your session history database. Run: hermes sessions repair to fix it (a backup is made first).\nDetails: %v\n", err)
		return 1
	}
	defer db.Close()

	sid := strArg(c, "session_id")
	var ids []string
	if sid != "" {
		resolved, ok, err := db.ResolveID(sid)
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if !ok {
			fmt.Fprintf(c.Stdout, "No session '%s'. Run: hermes sessions list to find the id.\n", sid)
			return 1
		}
		ids = []string{resolved}
	} else {
		ids, err = db.ListExportIDs()
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if len(ids) == 0 {
			fmt.Fprint(c.Stdout, "No sessions found.\n")
			return 0
		}
	}

	var w io.Writer = c.Stdout
	var closer io.Closer
	if output != "" && output != "-" {
		f, err := os.Create(output)
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		w, closer = f, f
	}
	defer func() {
		if closer != nil {
			closer.Close()
		}
	}()

	for _, id := range ids {
		line, err := db.ExportSessionJSON(id, sid == "")
		if err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
		if line == "" {
			continue
		}
		if _, err := io.WriteString(w, line+"\n"); err != nil {
			fmt.Fprintf(c.Stderr, "Error: %v\n", err)
			return 1
		}
	}
	if output != "" && output != "-" {
		noun := "sessions"
		if sid != "" {
			noun = "session"
		}
		fmt.Fprintf(c.Stdout, "Exported %d %s to %s\n", len(ids), noun, output)
	}
	return 0
}

func cmdInsights(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprint(c.Stdout, "  No session data yet.\n")
		return 0
	}
	days := intArg(c, "days", 30)
	if days <= 0 {
		days = 30
	}
	source := strArg(c, "source")
	db, err := store.Open(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error generating insights: %v\n", err)
		return 0
	}
	defer db.Close()
	cutoff := float64(time.Now().Unix()) - float64(days)*86400
	// Count sessions with last activity in the window (hidden/archived excluded to match typical human view).
	q := `SELECT COUNT(*) FROM sessions s WHERE s.hidden = 0 AND s.archived = 0 AND COALESCE(s.last_activity_at, s.started_at) >= ?`
	args := []any{cutoff}
	if source != "" {
		q += " AND (s.source = ? OR (s.source = 'local' AND s.created_source = ?))"
		args = append(args, source, source)
	}
	var n int
	if err := db.SQL.QueryRow(q, args...).Scan(&n); err != nil {
		fmt.Fprintf(c.Stdout, "Error generating insights: %v\n", err)
		return 0
	}
	if n == 0 {
		src := ""
		if source != "" {
			src = " (source: " + source + ")"
		}
		fmt.Fprintf(c.Stdout, "  No sessions found in the last %d days%s.\n", days, src)
		return 0
	}
	fmt.Fprintf(c.Stderr, "hermes insights (non-empty report): not implemented yet in hermes-agent-go (see PARITY.md)\n")
	return 70
}

func cmdSessionsExportMarkdown(c *Ctx, dbPath, format, output string) int {
	if output == "-" {
		fmt.Fprintln(c.Stdout, "Markdown/QMD export writes files; stdout (-) is only supported with --format jsonl.")
		return 1
	}
	outDir := output
	if outDir == "" {
		outDir = filepath.Join(home.Dir(), "session-exports")
	}
	db, err := store.Open(dbPath)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Could not open your session history database. Run: hermes sessions repair to fix it (a backup is made first).\nDetails: %v\n", err)
		return 1
	}
	defer db.Close()
	sid := strArg(c, "session_id")
	if sid == "" {
		fmt.Fprintln(c.Stdout, "Refusing bulk export without a filter. Pass --session-id or at least one filter (e.g. --older-than 90, --source telegram).")
		return 1
	}
	resolved, ok, err := db.ResolveID(sid)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintf(c.Stdout, "No session '%s'. Run: hermes sessions list to find the id.\n", sid)
		return 1
	}
	line, err := db.ExportSessionJSON(resolved, false)
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if line == "" {
		fmt.Fprintf(c.Stdout, "No session '%s'. Run: hermes sessions list to find the id.\n", sid)
		return 1
	}
	var session map[string]any
	if err := json.Unmarshal([]byte(line), &session); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	force := boolArg(c, "force")
	exportedAt := float64(time.Now().Unix())
	// Prefer sub-second accuracy when available.
	exportedAt = float64(time.Now().UnixNano()) / 1e9
	path, err := store.WriteSessionMarkdown(session, outDir, format, exportedAt, force)
	if err != nil {
		existPath := path
		if pe, ok := err.(*os.PathError); ok && existPath == "" {
			existPath = pe.Path
		}
		if errors.Is(err, os.ErrExist) {
			fmt.Fprintf(c.Stdout, "Export already exists: %s. Pass --force to overwrite.\n", existPath)
			return 1
		}
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	if err := store.AppendManifestEntry(outDir, session, path, format, exportedAt); err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	msgs, _ := session["messages"].([]any)
	nmsg := len(msgs)
	fmt.Fprintf(c.Stdout, "Exported 1 session (%d message%s) to %s\n", nmsg, plural(nmsg), path)
	return 0
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func cmdLogs(c *Ctx) int {
	if boolArg(c, "follow") {
		fmt.Fprintln(c.Stderr, "hermes logs -f: not implemented yet in hermes-agent-go (see PARITY.md)")
		return 70
	}
	res := logs.Run(logs.Options{
		Name:      strArg(c, "log_name"),
		NumLines:  intArg(c, "lines", 50),
		Level:     strArg(c, "level"),
		Session:   strArg(c, "session"),
		Since:     strArg(c, "since"),
		Component: strArg(c, "component"),
	})
	fmt.Fprint(c.Stdout, res.Stdout)
	return res.Code
}

func strArg(c *Ctx, key string) string {
	v, _ := c.Args[key].(string)
	return v
}

func boolArg(c *Ctx, key string) bool {
	v, _ := c.Args[key].(bool)
	return v
}

func intArg(c *Ctx, key string, def int) int {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, err := strconv.Atoi(x)
		if err != nil {
			return def
		}
		return n
	}
	return def
}
