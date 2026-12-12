package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Official hermes_cli/sessions_cmd.py: rename, pin, unpin, pinned, stats, delete.
func init() {
	Register("sessions rename", cmdSessionsRename)
	Register("sessions pin", func(c *Ctx) int { return cmdSessionsPin(c, true) })
	Register("sessions unpin", func(c *Ctx) int { return cmdSessionsPin(c, false) })
	Register("sessions pinned", cmdSessionsPinned)
	Register("sessions stats", cmdSessionsStats)
	Register("sessions delete", cmdSessionsDelete)
}

const openStoreFailed = "Could not open your session history database. Run: hermes sessions repair to fix it (a backup is made first).\nDetails: %v\n"

func sessionsNotFound(c *Ctx, ref string) int {
	fmt.Fprintf(c.Stdout, "No session '%s'. Run: hermes sessions list to find the id.\n", ref)
	return 1
}

// openSessionsWriter opens state.db as official open_persistence(eager=True): creates the store.
func openSessionsWriter(c *Ctx) (*store.DB, bool) {
	db, err := store.Open(store.DefaultPath(home.Dir()))
	if err != nil {
		fmt.Fprintf(c.Stdout, openStoreFailed, err)
		return nil, false
	}
	return db, true
}

func listArgStrings(c *Ctx, key string) []string {
	var out []string
	switch v := c.Args[key].(type) {
	case []any:
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	case []string:
		out = v
	case string:
		out = []string{v}
	}
	return out
}

func cmdSessionsRename(c *Ctx) int {
	db, ok := openSessionsWriter(c)
	if !ok {
		return 1
	}
	defer db.Close()
	ref := strArg(c, "session_id")
	id, found, err := db.ResolveID(ref)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if !found {
		return sessionsNotFound(c, ref)
	}
	title := strings.Join(listArgStrings(c, "title"), " ")
	if strings.TrimSpace(title) == "" {
		fmt.Fprintln(c.Stdout, "Error: title cannot be empty or whitespace-only.")
		return 1
	}
	if strings.ContainsAny(title, "\n\r") {
		fmt.Fprintln(c.Stdout, "Error: title cannot contain newlines.")
		return 1
	}
	changed, err := db.SetUserTitle(id, title)
	var te *store.TitleError
	if errors.As(err, &te) {
		fmt.Fprintf(c.Stdout, "Error: %s\n", te.Msg)
		return 1
	}
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if !changed {
		// Official: an unchanged CAS reads as "not found" too (set_title returned False).
		cur, _ := db.GetTitle(id)
		if san, _ := store.SanitizeTitle(title); cur != san {
			return sessionsNotFound(c, ref)
		}
	}
	fmt.Fprintf(c.Stdout, "Session '%s' renamed to: %s\n", id, title)
	return 0
}

func cmdSessionsPin(c *Ctx, pinning bool) int {
	db, ok := openSessionsWriter(c)
	if !ok {
		return 1
	}
	defer db.Close()
	failures := 0
	verb := "Unpinned"
	if pinning {
		verb = "Pinned"
	}
	for _, raw := range listArgStrings(c, "session_ids") {
		id, found, err := db.ResolveID(raw)
		if err == nil && found {
			var changed bool
			changed, err = db.SetPinned(id, pinning)
			if err == nil && changed {
				title, _ := db.GetTitle(id)
				suffix := ""
				if title != "" {
					suffix = "  (" + title + ")"
				}
				fmt.Fprintf(c.Stdout, "%s session '%s'.%s\n", verb, id, suffix)
				continue
			}
		}
		failures += sessionsNotFound(c, raw)
	}
	if failures > 0 {
		return 1
	}
	return 0
}

func pyTitleClip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func pyLJust(s string, w int) string {
	if n := len([]rune(s)); n < w {
		return s + strings.Repeat(" ", w-n)
	}
	return s
}

func cmdSessionsPinned(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		if boolArg(c, "json") {
			fmt.Fprintln(c.Stdout, "[]")
		} else {
			fmt.Fprintln(c.Stdout, "No pinned sessions. Pin one with: hermes sessions pin <session_id>")
		}
		return 0
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, openStoreFailed, err)
		return 1
	}
	defer db.Close()
	var exclude []string
	if strArg(c, "source") == "" {
		exclude = []string{"tool"}
	}
	rows, err := db.ListPinned(exclude)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		var arr []any
		for _, s := range rows {
			m := pyval.NewMap()
			m.Set("id", s["id"])
			m.Set("title", s["title"])
			m.Set("source", s["source"])
			m.Set("last_active", pyFloatish(s["last_active"]))
			m.Set("message_count", s["message_count"])
			arr = append(arr, m)
		}
		if arr == nil {
			arr = []any{}
		}
		fmt.Fprintln(c.Stdout, pyJSONIndent2(arr))
		return 0
	}
	if len(rows) == 0 {
		fmt.Fprintln(c.Stdout, "No pinned sessions. Pin one with: hermes sessions pin <session_id>")
		return 0
	}
	fmt.Fprintf(c.Stdout, "%s %s %s %s\n%s\n", pyLJust("Title", 32), pyLJust("Last Active", 13), pyLJust("Src", 9), "ID", strings.Repeat("─", 100))
	for _, s := range rows {
		id, _ := s["id"].(string)
		title, _ := s["title"].(string)
		if title == "" {
			title, _ = s["preview"].(string)
		}
		if title == "" {
			title = "—"
		}
		src, _ := s["source"].(string)
		if src == "" {
			src = "-"
		}
		fmt.Fprintf(c.Stdout, "%s %s %s %s\n", pyLJust(pyTitleClip(title, 30), 32), pyLJust(store.RelativeTime(s["last_active"], time.Now()), 13), pyLJust(src, 9), id)
	}
	return 0
}

// pyFloatish keeps a REAL column a float for Python json.dumps (1614859210.0).
func pyFloatish(v any) any {
	switch x := v.(type) {
	case int64:
		return float64(x)
	case int:
		return float64(x)
	}
	return v
}

// pyJSONIndent2 renders json.dumps(value, indent=2) for the pinned --json payload.
func pyJSONIndent2(v any) string {
	return indentPy(v, 0)
}

func indentPy(v any, depth int) string {
	pad := strings.Repeat("  ", depth+1)
	end := strings.Repeat("  ", depth)
	switch x := v.(type) {
	case []any:
		if len(x) == 0 {
			return "[]"
		}
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = pad + indentPy(e, depth+1)
		}
		return "[\n" + strings.Join(parts, ",\n") + "\n" + end + "]"
	case *pyval.Map:
		if len(x.Keys) == 0 {
			return "{}"
		}
		parts := make([]string, 0, len(x.Keys))
		for _, k := range x.Keys {
			parts = append(parts, pad+pyval.JSONDumps(k)+": "+indentPy(x.M[k], depth+1))
		}
		return "{\n" + strings.Join(parts, ",\n") + "\n" + end + "}"
	}
	return pyval.JSONDumps(v)
}

func cmdSessionsStats(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprint(c.Stdout, "Total sessions: 0\nTotal messages: 0\n")
		return 0
	}
	db, err := store.OpenReadOnly(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, openStoreFailed, err)
		return 1
	}
	defer db.Close()
	total, err1 := db.CountSessions()
	msgs, err2 := db.CountMessages()
	if err := errors.Join(err1, err2); err != nil {
		fmt.Fprintf(c.Stdout, "Error: session database needs migration — run any writing hermes command first (%v)\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Total sessions: %d\nTotal messages: %d\n", total, msgs)
	for _, src := range []string{"cli", "telegram", "discord", "whatsapp", "slack"} {
		if n, err := db.SurfaceSessionCount(src); err == nil && n > 0 {
			fmt.Fprintf(c.Stdout, "  %s: %d sessions\n", src, n)
		}
	}
	if st, err := os.Stat(path); err == nil {
		fmt.Fprintf(c.Stdout, "Database size: %.1f MB\n", float64(st.Size())/(1024*1024))
	}
	return 0
}

// confirmOrExitCode is official _confirm_or_exit_code: -1 to proceed, else the exit code.
func confirmOrExitCode(c *Ctx, prompt string) int {
	return confirmSessionAction(c, prompt, "Cancelled.", "--yes")
}

func confirmSessionAction(c *Ctx, prompt, declined, unattended string) int {
	fmt.Fprint(c.Stdout, prompt)
	line, err := bufio.NewReader(c.Stdin).ReadString('\n')
	if err == io.EOF && line == "" {
		fmt.Fprintln(c.Stdout)
		if f, ok := c.Stdin.(*os.File); ok && isTTY(f) {
			fmt.Fprintln(c.Stdout, declined)
			return 0
		}
		hint := "Run it from an interactive terminal."
		if unattended != "" {
			hint = "Pass " + unattended + " to run it unattended."
		}
		fmt.Fprintln(c.Stdout, "No answer on a non-interactive stdin; nothing was changed.", hint)
		return 1
	}
	ans := strings.ToLower(strings.TrimSpace(line))
	if ans == "y" || ans == "yes" {
		return -1
	}
	fmt.Fprintln(c.Stdout, declined)
	return 0
}

func cmdSessionsDelete(c *Ctx) int {
	db, ok := openSessionsWriter(c)
	if !ok {
		return 1
	}
	defer db.Close()
	ref := strArg(c, "session_id")
	id, found, err := db.ResolveID(ref)
	if err != nil || !found {
		return sessionsNotFound(c, ref)
	}
	pinned, _ := db.IsPinned(id)
	note := ""
	if pinned {
		note = " (this session is PINNED)"
	}
	if !boolArg(c, "yes") {
		if code := confirmOrExitCode(c, fmt.Sprintf("Delete session '%s'%s and all its messages? [y/N] ", id, note)); code >= 0 {
			return code
		}
	} else if note != "" {
		fmt.Fprintf(c.Stdout, "Warning: deleting a pinned session '%s'.\n", id)
	}
	removed, err := db.DeleteSession(id)
	var guarded *store.ErrSessionWriteGuarded
	var refusal *store.AuthorityRefusal
	switch {
	case errors.As(err, &guarded):
		fmt.Fprintf(c.Stdout, "Cannot delete active session: %s\n", guarded.Msg)
		return 1
	case errors.As(err, &refusal):
		switch refusal.Reason {
		case "unknown_execution":
			fmt.Fprintf(c.Stdout, "Cannot delete session '%s': a turn was lost across a gateway restart. Acknowledge it first with: hermes sessions discard %s\n", id, id)
		case "session_busy":
			fmt.Fprintf(c.Stdout, "Cannot delete session '%s': it has a queued or running turn. Wait for it to finish (or stop it), then retry.\n", id)
		default:
			fmt.Fprintf(c.Stdout, "Cannot delete session '%s': %s\n", id, refusal.Reason)
		}
		return 1
	case err != nil:
		fmt.Fprintf(c.Stdout, "Error: %v\n", err)
		return 1
	}
	if len(removed) == 0 {
		return sessionsNotFound(c, ref)
	}
	store.RemoveSessionFiles(filepath.Join(home.Dir(), "sessions"), removed)
	fmt.Fprintf(c.Stdout, "Deleted session '%s'.\n", id)
	return 0
}
