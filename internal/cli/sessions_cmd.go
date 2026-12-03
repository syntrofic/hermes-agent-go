package cli

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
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
	if format != "jsonl" {
		fmt.Fprintf(c.Stderr, "hermes sessions export --format %s: not implemented yet in hermes-agent-go (see PARITY.md)\n", format)
		return 70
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

func cmdLogs(c *Ctx) int {
	name := strArg(c, "log_name")
	if name == "" {
		name = "agent"
	}
	files := map[string]string{
		"agent": "agent.log", "errors": "errors.log", "gateway": "gateway.log",
		"gui": "gui.log", "desktop": "desktop.log", "update": "update.log", "handoff": "handoff.log",
	}
	filename, ok := files[name]
	if !ok {
		var names []string
		for k := range files {
			names = append(names, k)
		}
		fmt.Fprintf(c.Stdout, "Unknown log: '%s'. Available: %s\n", name, strings.Join(sorted(names), ", "))
		return 1
	}
	path := home.Dir() + "/logs/" + filename
	n := intArg(c, "lines", 50)
	if n <= 0 {
		n = 50
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(c.Stdout, "Log file not found: %s\n(Logs are created when Hermes runs — try 'hermes chat' first)\n", path)
			return 1
		}
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	lines := splitKeep(string(data))
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	fmt.Fprintf(c.Stdout, "--- %s/logs/%s (last %d) ---\n", home.Display(), filename, n)
	for _, line := range lines {
		fmt.Fprint(c.Stdout, line)
	}
	return 0
}

func splitKeep(s string) []string {
	if s == "" {
		return nil
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		out = append(out, s[start:])
	}
	return out
}

func sorted(in []string) []string {
	out := append([]string{}, in...)
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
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
