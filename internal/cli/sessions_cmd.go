package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/logs"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	Register("sessions", cmdSessionsDefault)
	Register("sessions list", cmdSessionsList)
	Register("sessions browse", cmdSessionsBrowse)
	Register("sessions export", cmdSessionsExport)
	Register("insights", cmdInsights)
	Register("logs", cmdLogs)
}

func cmdSessionsDefault(c *Ctx) int {
	// Bare `hermes sessions`: browse on a TTY, else list.
	if stdinIsTTY(c.Stdin) && stdoutIsTTY(c.Stdout) {
		return cmdSessionsBrowse(c)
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
	return cmdSessionsExportTranscript(c, path, format, output)
}

func cmdInsights(c *Ctx) int {
	fmt.Fprintln(c.Stdout, sessionInsightsText(store.DefaultPath(home.Dir()), intArg(c, "days", 30), strArg(c, "source")))
	return 0
}

func sessionInsightsText(path string, days int, source string) string {
	if !store.Exists(path) {
		return "  No session data yet."
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		return fmt.Sprintf("Error generating insights: %v", err)
	}
	defer db.Close()
	report, err := db.SessionInsights(days, source, time.Now())
	if err != nil {
		return fmt.Sprintf("Error generating insights: %v", err)
	}
	return report.Terminal()
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func cmdLogs(c *Ctx) int {
	opts := logs.Options{
		Follow:    boolArg(c, "follow"),
		Name:      strArg(c, "log_name"),
		NumLines:  intArg(c, "lines", 50),
		Level:     strArg(c, "level"),
		Session:   strArg(c, "session"),
		Since:     strArg(c, "since"),
		Component: strArg(c, "component"),
	}
	if opts.Follow {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return logs.Follow(ctx, c.Stdout, opts)
	}
	res := logs.Run(opts)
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
