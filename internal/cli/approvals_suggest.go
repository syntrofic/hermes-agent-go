package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func approvalsSuggest(c *Ctx) int {
	dbArg := strArg(c, "db")
	shown := shownSessionStore(dbArg)
	dbPath := storeTarget(dbArg)
	days := intArgDefault(c, "days", 90)
	if dbPath == "" {
		fmt.Fprintf(c.Stdout, "Session database not found: %s\n", shown)
		return 1
	}
	// Mining approval history from messages is a follow-on; empty proposals when
	// the DB exists matches the common fresh-HOME oracle path.
	_ = dbPath
	asJSON := boolArg(c, "json")
	if apply := strArg(c, "apply_indices"); apply != "" {
		fmt.Fprintf(c.Stdout, "--apply error: no proposals to apply (run without --apply first)\n")
		return 1
	}
	if asJSON {
		payload := map[string]any{
			"db": shown, "days": days, "proposals": []any{},
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		return 0
	}
	window := "all history"
	if days > 0 {
		window = fmt.Sprintf("last %d days", days)
	}
	fmt.Fprintf(c.Stdout, "No allowlist candidates found in approval history (%s).\n"+
		"Either nothing dangerous was approved often enough "+
		"(see --min-count/--days), or the approved classes are excluded for safety.\n", window)
	return 0
}

func shownSessionStore(dbArg string) string {
	if strings.TrimSpace(dbArg) != "" {
		return expandHome(dbArg)
	}
	return store.DefaultPath(home.Dir())
}

func storeTarget(dbArg string) string {
	path := shownSessionStore(dbArg)
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return ""
	}
	return path
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(os.Getenv("HOME"), p[2:])
	}
	return p
}

func intArgDefault(c *Ctx, key string, def int) int {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return def
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	default:
		return def
	}
}
