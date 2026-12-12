package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// cmdSessionsExportTranscript applies the shared selection rules before
// dispatching to each renderer in hermes_cli.sessions_cmd._cmd_export.
func cmdSessionsExportTranscript(c *Ctx, path, format, output string) int {
	db, err := store.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, openStoreFailed, err)
		return 1
	}
	defer db.Close()
	filtered := anyFilterArgs(c)
	var filters store.PruneFilters
	var description string
	if filtered {
		filters, description, _, err = buildPruneFilters(c)
		if err != nil {
			fmt.Fprintf(c.Stdout, "Error: %v\n", err)
			return 1
		}
		filters.IncludePinned = true
		filters.Archived = nil
	}
	sessionID := strArg(c, "session_id")
	var ids []string
	if sessionID != "" {
		id, ok, err := db.ResolveID(sessionID)
		if err != nil {
			return sessionExportError(c, err)
		}
		if !ok {
			return sessionsNotFound(c, sessionID)
		}
		ids = []string{id}
	}
	only := strArg(c, "only") != ""
	if only && format != "jsonl" && format != "md" {
		fmt.Fprintln(c.Stdout, "--only user-prompts supports --format jsonl or md.")
		return 1
	}
	if format == "html" && (output == "" || output == "-") {
		fmt.Fprintln(c.Stdout, "HTML export requires an output file path.")
		return 1
	}
	if format == "jsonl" && !only && output == "" {
		fmt.Fprintln(c.Stdout, "JSONL export requires an output path (use - for stdout).")
		return 1
	}
	markdown := !only && (format == "md" || format == "qmd")
	if markdown {
		switch {
		case output == "-":
			fmt.Fprintln(c.Stdout, "Markdown/QMD export writes files; stdout (-) is only supported with --format jsonl.")
			return 1
		case boolArg(c, "delete_after_verified") && !boolArg(c, "yes"):
			fmt.Fprintln(c.Stdout, "--delete-after-verified requires --yes.")
			return 1
		case boolArg(c, "delete_after_verified") && sessionID == "":
			fmt.Fprintln(c.Stdout, "--delete-after-verified is only supported with --session-id.")
			return 1
		case sessionID == "" && !filtered:
			fmt.Fprintln(c.Stdout, "Refusing bulk export without a filter. Pass --session-id or at least one filter (e.g. --older-than 90, --source telegram).")
			return 1
		}
	}
	trace := format == "trace"
	upload := trace && boolArg(c, "upload")
	if sessionID == "" {
		switch {
		case filtered:
			if upload {
				fmt.Fprintln(c.Stdout, "--upload exports one session: pass --session-id (or drop filters to use the most recent).")
				return 1
			}
			candidates, err := db.ListPruneCandidates(filters, false)
			if err != nil {
				return sessionExportError(c, err)
			}
			if boolArg(c, "dry_run") {
				printExportPreview(c, candidates, description)
				return 0
			}
			for _, row := range candidates {
				ids = append(ids, row.ID)
			}
		case trace:
			recent, err := db.MostRecentTraceSession()
			if err != nil {
				return sessionExportError(c, err)
			}
			if recent == "" {
				fmt.Fprintln(c.Stdout, "No session found to export. Pass --session-id.")
				return 1
			}
			ids = []string{recent}
		case boolArg(c, "dry_run"):
			fmt.Fprintln(c.Stdout, "--dry-run requires at least one filter.")
			return 1
		default:
			ids, err = db.ListExportIDs()
			if err != nil {
				return sessionExportError(c, err)
			}
		}
	}
	if markdown {
		return exportMarkdown(c, db, ids, format, output, sessionID != "")
	}
	if trace {
		if upload {
			return uploadSessionTrace(c, db, ids[0])
		}
		return exportTrace(c, db, ids, output)
	}
	if format == "jsonl" && !only {
		return exportSnapshots(c, db, ids, output, sessionID != "", filtered)
	}

	var sessions []*pyval.Map
	for _, id := range ids {
		s, err := db.ExportTranscript(id, boolArg(c, "redact"))
		if err != nil {
			return sessionExportError(c, err)
		}
		if s != nil {
			sessions = append(sessions, s)
		} else if sessionID != "" {
			return sessionsNotFound(c, sessionID)
		}
	}
	name := "hermes_sessions." + format
	if len(sessions) == 1 {
		name = store.SessionExportFilename(pyval.Str(sessions[0].M["id"]), format)
	}
	output, err = sessionOutputInDir(output, name)
	if err != nil {
		return sessionExportError(c, err)
	}
	if only {
		content, count := store.RenderUserPrompts(sessions, format)
		return writeSessionOutput(c, output, content, fmt.Sprintf("Exported %d prompt%s to %s", count, plural(count), output))
	}
	return writeSessionOutput(c, output, store.RenderSessionHTML(sessions),
		fmt.Sprintf("Exported %d session%s to %s (HTML)", len(sessions), plural(len(sessions)), output))
}

// Read sessions.max_export_messages like storage_limits.py. A missing,
// negative or invalid limit falls back to 20,000. Zero disables the probe.
func exportMessageLimit() int64 {
	const fallback = 20_000
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		return fallback
	}
	value, ok := config.GetNested(cfg, []string{"sessions", "max_export_messages"})
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case float64:
		value = int64(v)
	case bool:
		if v {
			return 1
		}
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(pyval.Str(value)), 10, 64)
	if err != nil || n < 0 {
		return fallback
	}
	return n
}

func exportSnapshots(c *Ctx, db *store.DB, ids []string, output string, single, filtered bool) int {
	if limit := exportMessageLimit(); limit > 0 {
		for _, id := range ids {
			var over bool
			err := db.SQL.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE session_id=? LIMIT 1 OFFSET ?)`, id, limit).Scan(&over)
			if err != nil {
				return sessionExportError(c, err)
			}
			if over {
				fmt.Fprintf(c.Stdout, "Error: Session '%s' has more than %s exportable messages; the JSON/JSONL backup is built in memory and capped per session. Use the dashboard Sessions page's streaming Export action, or set sessions.max_export_messages: 0 in config.yaml to disable the guard.\n", id, pyThousands(limit))
				return 1
			}
		}
	}
	var body strings.Builder
	var lastID string
	count := 0
	for _, id := range ids {
		s, err := db.ExportSnapshot(id, !single && !filtered, boolArg(c, "redact"))
		if err != nil {
			return sessionExportError(c, err)
		}
		if s == nil {
			if single {
				return sessionsNotFound(c, strArg(c, "session_id"))
			}
			continue
		}
		body.WriteString(pyval.JSONDumps(s))
		body.WriteByte('\n')
		lastID = pyval.Str(s.M["id"])
		count++
	}
	name := "hermes_sessions.jsonl"
	if count == 1 {
		name = store.SessionExportFilename(lastID, "jsonl")
	}
	path, err := sessionOutputInDir(output, name)
	if err != nil {
		return sessionExportError(c, err)
	}
	noun := "sessions"
	if single {
		noun = "session"
	}
	return writeSessionOutput(c, path, body.String(), fmt.Sprintf("Exported %d %s to %s", count, noun, path))
}

func sessionExportError(c *Ctx, err error) int {
	if errors.Is(err, store.ErrTraceRedaction) {
		fmt.Fprintln(c.Stdout, err)
	} else {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
	}
	return 1
}

func printExportPreview(c *Ctx, rows []store.PruneCandidate, description string) {
	fmt.Fprintf(c.Stdout, "Would export %d session(s) (%s).\n", len(rows), description)
	for _, row := range rows[:min(100, len(rows))] {
		fmt.Fprintf(c.Stdout, "  %s  %s\n", row.ID, row.Source)
	}
	if len(rows) > 100 {
		printTruncated(c, len(rows)-100)
	}
}

func sessionOutputInDir(output, name string) (string, error) {
	if output == "" || output == "-" {
		return output, nil
	}
	info, _ := os.Stat(output)
	if strings.HasSuffix(output, "/") || (info != nil && info.IsDir()) {
		if !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\\x00") {
			return "", fmt.Errorf("invalid session id for export filename")
		}
		if err := os.MkdirAll(output, 0o700); err != nil {
			return "", err
		}
		if !strings.HasSuffix(output, "/") {
			output += "/"
		}
		return output + name, nil
	}
	return output, nil
}

func writeSessionOutput(c *Ctx, output, content, summary string) int {
	if output == "" || output == "-" {
		if _, err := io.WriteString(c.Stdout, content); err != nil {
			return sessionExportError(c, err)
		}
		return 0
	}
	if err := os.WriteFile(output, []byte(content), 0o600); err != nil {
		return sessionExportError(c, err)
	}
	fmt.Fprintln(c.Stdout, summary)
	return 0
}

// The session ID comes from a potentially imported database. It must not
// redirect an automatically named file outside the chosen directory.
func traceFilename(id string) (string, error) {
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\\x00") {
		return "", fmt.Errorf("invalid session id for trace filename")
	}
	return id + ".trace.jsonl", nil
}

func exportTrace(c *Ctx, db *store.DB, ids []string, output string) int {
	single := len(ids) == 1
	if !single {
		if output == "" || output == "-" {
			output = filepath.Join(home.Dir(), "session-exports")
		} else {
			output = filepath.Clean(expandUser(output))
		}
		if err := os.MkdirAll(output, 0o700); err != nil {
			return sessionExportError(c, err)
		}
	}
	count := 0
	for _, id := range ids {
		messages, model, err := db.TraceConversation(id)
		if err != nil {
			return sessionExportError(c, err)
		}
		body, err := store.BuildTraceJSONL(messages, id, model, !boolArg(c, "no_redact"))
		if err != nil {
			return sessionExportError(c, err)
		}
		if body == "" {
			if single {
				fmt.Fprintf(c.Stdout, "No transcript to export for session '%s'.\n", id)
				return 1
			}
			continue
		}
		if single {
			path, err := sessionOutputInDir(output, id+".trace.jsonl")
			if err != nil {
				return sessionExportError(c, err)
			}
			return writeSessionOutput(c, path, body, "Exported 1 session trace to "+path)
		}
		name, err := traceFilename(id)
		if err != nil {
			return sessionExportError(c, err)
		}
		if err := os.WriteFile(filepath.Join(output, name), []byte(body), 0o600); err != nil {
			return sessionExportError(c, err)
		}
		count++
	}
	fmt.Fprintf(c.Stdout, "Exported %d session trace(s) to %s\n", count, output)
	return 0
}
