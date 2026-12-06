package cli

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/tools"

	_ "modernc.org/sqlite"
)

// Official hermes_cli/approvals_suggest.py — mine implied approvals from state.db
// terminal tool_calls whose paired tool results are not BLOCKED markers.

var (
	unsafeClassRe = regexp.MustCompile(`(?i)` + strings.Join([]string{
		`delete`, `\brm\b`, `destro`, `wipe`, `format`, `\bdisk\b`, `block device`, `\bdd\b`,
		`fork bomb`, `kill (?:all )?process`, `kill all`, `self-termination`, `shutdown`, `reboot`,
		`\bsudo\b`, `privilege`, `credential`, `\bssh\b`, `shell.rc`, `system config`, `system file`,
		`\bsql\b`, `\bchown\b`, `\bchmod\b`, `writable`, `overwrite`, `in-place edit`,
		`registry`,
		`pipe`, `obfuscation`, `remote content`, `remote script`, `heredoc`, `encoded`,
		`command substitution`, `process substitution`,
		`hardline`, `too complex to scan`,
	}, "|"))

	unsafeRootBinaries = map[string]struct{}{
		"rm": {}, "rmdir": {}, "unlink": {}, "shred": {}, "dd": {}, "fdisk": {}, "parted": {}, "wipefs": {},
		"sudo": {}, "doas": {}, "su": {}, "chmod": {}, "chown": {}, "chgrp": {},
		"kill": {}, "killall": {}, "pkill": {},
		"halt": {}, "shutdown": {}, "reboot": {}, "poweroff": {}, "init": {},
		"del": {}, "format": {}, "truncate": {}, "mkswap": {},
	}

	blockMarkers = []string{
		"BLOCKED (hardline)", "BLOCKED: User denied", "BLOCKED: Action ",
		"BLOCKED: Command flagged as dangerous", "BLOCKED: approval required",
		"BLOCKED: Failed to send approval request", "The user has NOT consented",
		"Asking the user for approval", "approval_required", "BLOCKED by user deny rule",
	}

	allowlistShellOpRe = regexp.MustCompile(`[;&|]|` + "`")
)

type allowlistProposal struct {
	Pattern  string
	Kind     string // glob | class
	Count    int
	Classes  map[string]struct{}
	Examples []string
}

func (p *allowlistProposal) addExample(command string) {
	short := strings.TrimSpace(command)
	if len(short) > 100 {
		short = short[:97] + "..."
	}
	for _, e := range p.Examples {
		if e == short {
			return
		}
	}
	if len(p.Examples) < 3 {
		p.Examples = append(p.Examples, short)
	}
}

func approvalsSuggest(c *Ctx) int {
	dbArg := strArg(c, "db")
	shown := shownSessionStore(dbArg)
	dbPath := storeTarget(dbArg)
	days := intArgDefault(c, "days", 90)
	minCount := intArgDefault(c, "min_count", 2)
	limit := intArgDefault(c, "limit", 20)
	if dbPath == "" {
		fmt.Fprintf(c.Stdout, "Session database not found: %s\n", shown)
		return 1
	}

	existing := loadPermanentAllowlist()
	records := scanApprovalHistory(dbPath, days)
	proposals := buildAllowlistProposals(records, existing, minCount, limit)
	asJSON := boolArg(c, "json")

	if apply := strArg(c, "apply_indices"); apply != "" {
		indices, err := parseApplyIndices(apply, len(proposals))
		if err != nil {
			fmt.Fprintf(c.Stdout, "--apply error: %v\n", err)
			return 1
		}
		merged, applied, err := applyAllowlistProposals(proposals, indices)
		if err != nil {
			fmt.Fprintf(c.Stdout, "--apply error: %v\n", err)
			return 1
		}
		if asJSON {
			type applyJSON struct {
				Applied       []string `json:"applied"`
				AllowlistSize int      `json:"allowlist_size"`
			}
			enc := json.NewEncoder(c.Stdout)
			_ = enc.Encode(applyJSON{Applied: applied, AllowlistSize: len(merged)})
			return 0
		}
		fmt.Fprintln(c.Stdout, "Added to command_allowlist:")
		for _, pattern := range applied {
			fmt.Fprintf(c.Stdout, "  + %s\n", pattern)
		}
		fmt.Fprintf(c.Stdout, "\ncommand_allowlist now has %d entries (~/.hermes/config.yaml).\n", len(merged))
		return 0
	}

	if asJSON {
		type propJSON struct {
			N        int      `json:"n"`
			Pattern  string   `json:"pattern"`
			Kind     string   `json:"kind"`
			Count    int      `json:"count"`
			Classes  []string `json:"classes"`
			Examples []string `json:"examples"`
		}
		type payloadJSON struct {
			DB        string     `json:"db"`
			Days      int        `json:"days"`
			Proposals []propJSON `json:"proposals"`
		}
		plist := make([]propJSON, 0, len(proposals))
		for i, p := range proposals {
			classes := make([]string, 0, len(p.Classes))
			for cls := range p.Classes {
				classes = append(classes, cls)
			}
			sort.Strings(classes)
			ex := p.Examples
			if ex == nil {
				ex = []string{}
			}
			plist = append(plist, propJSON{
				N: i + 1, Pattern: p.Pattern, Kind: p.Kind, Count: p.Count,
				Classes: classes, Examples: ex,
			})
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payloadJSON{DB: shown, Days: days, Proposals: plist})
		return 0
	}

	renderAllowlistProposals(c, proposals, days)
	return 0
}

func renderAllowlistProposals(c *Ctx, proposals []allowlistProposal, days int) {
	window := "all history"
	if days > 0 {
		window = fmt.Sprintf("last %d days", days)
	}
	if len(proposals) == 0 {
		fmt.Fprintf(c.Stdout, "No allowlist candidates found in approval history (%s).\n"+
			"Either nothing dangerous was approved often enough "+
			"(see --min-count/--days), or the approved classes are excluded for safety.\n", window)
		return
	}
	fmt.Fprintf(c.Stdout, "Proposed command_allowlist additions (from approval history, %s):\n\n", window)
	for i, p := range proposals {
		kind := ""
		if p.Kind == "class" {
			kind = " (class key)"
		}
		fmt.Fprintf(c.Stdout, "  %d. %s    — approved %dx%s\n", i+1, p.Pattern, p.Count, kind)
		classes := make([]string, 0, len(p.Classes))
		for cls := range p.Classes {
			classes = append(classes, cls)
		}
		sort.Strings(classes)
		for _, cls := range classes {
			fmt.Fprintf(c.Stdout, "       class: %s\n", cls)
		}
		for _, ex := range p.Examples {
			fmt.Fprintf(c.Stdout, "       e.g. %s\n", ex)
		}
	}
	fmt.Fprint(c.Stdout, "\nNothing has been changed. Apply selected entries with:\n"+
		"  hermes approvals suggest --apply 1,3\n"+
		"Entries are merged into command_allowlist in ~/.hermes/config.yaml.\n")
}

func scanApprovalHistory(dbPath string, days int) [][2]string {
	since := 0.0
	if days > 0 {
		since = float64(time.Now().UnixNano())/1e9 - float64(days)*86400
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil
	}
	defer db.Close()

	blocked := map[string]struct{}{}
	rows, err := db.Query(
		`SELECT tool_call_id, content FROM messages
		 WHERE role='tool' AND tool_call_id IS NOT NULL AND timestamp >= ?
		 AND (content LIKE '%BLOCKED%' OR content LIKE '%approval%')`, since)
	if err == nil {
		for rows.Next() {
			var id string
			var content sql.NullString
			if rows.Scan(&id, &content) != nil {
				continue
			}
			body := content.String
			for _, marker := range blockMarkers {
				if strings.Contains(body, marker) {
					blocked[id] = struct{}{}
					break
				}
			}
		}
		rows.Close()
	}

	var records [][2]string
	rows, err = db.Query(
		`SELECT tool_calls FROM messages
		 WHERE role='assistant' AND tool_calls IS NOT NULL
		 AND tool_calls LIKE '%terminal%' AND timestamp >= ?`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var calls []map[string]any
		if json.Unmarshal([]byte(raw), &calls) != nil {
			continue
		}
		for _, call := range calls {
			fn, _ := call["function"].(map[string]any)
			if fn == nil {
				continue
			}
			name, _ := fn["name"].(string)
			if name != "terminal" {
				continue
			}
			id, _ := call["id"].(string)
			if _, hit := blocked[id]; hit {
				continue
			}
			argsRaw, _ := fn["arguments"].(string)
			var args map[string]any
			if json.Unmarshal([]byte(argsRaw), &args) != nil {
				continue
			}
			command, _ := args["command"].(string)
			command = strings.TrimSpace(command)
			if command == "" {
				continue
			}
			if v := tools.DetectCommand(command); v.Hardline {
				continue
			}
			if tools.HardlineScanIncomplete(command) {
				continue
			}
			v := tools.DetectCommand(command)
			if !v.Dangerous || v.Desc == "" {
				continue
			}
			records = append(records, [2]string{command, v.Desc})
		}
	}
	return records
}

func normalizeSuggestCommand(command string) string {
	// Official also folds resolved hermes/user home prefixes; whitespace collapse is enough
	// for the common git-push mining path recorded in the oracle.
	return strings.Join(strings.Fields(command), " ")
}

func isUnsafeClass(description string) bool {
	return unsafeClassRe.MatchString(description)
}

func unsafeRootBinary(token string) bool {
	tok := strings.ToLower(token)
	if i := strings.LastIndexAny(tok, `/\`); i >= 0 {
		tok = tok[i+1:]
	}
	if _, ok := unsafeRootBinaries[tok]; ok {
		return true
	}
	return strings.HasPrefix(tok, "mkfs")
}

func hasAllowlistShellOperator(command string) bool {
	// Pragmatic: unquoted shell control chars disqualify a glob (official is quote-aware).
	return allowlistShellOpRe.MatchString(command)
}

func deriveAllowlistGlob(normalized string) string {
	if hasAllowlistShellOperator(normalized) {
		return ""
	}
	tokens := strings.Fields(normalized)
	if len(tokens) == 0 || unsafeRootBinary(tokens[0]) {
		return ""
	}
	if len(tokens) == 1 {
		return tokens[0]
	}
	second := tokens[1]
	if strings.HasPrefix(second, "-") || strings.ContainsAny(second, "*?[$") {
		return tokens[0] + " *"
	}
	return tokens[0] + " " + second + " *"
}

func globMatchesSource(glob, command string) bool {
	command = strings.TrimSpace(command)
	if hasAllowlistShellOperator(command) {
		return false
	}
	if command == glob {
		return true
	}
	ok, err := filepath.Match(glob, command)
	return err == nil && ok
}

func buildAllowlistProposals(records [][2]string, existing map[string]struct{}, minCount, limit int) []allowlistProposal {
	if minCount < 1 {
		minCount = 1
	}
	if limit < 1 {
		limit = 1
	}
	byPattern := map[string]*allowlistProposal{}
	for _, rec := range records {
		command, description := rec[0], rec[1]
		if isUnsafeClass(description) {
			continue
		}
		raw := normalizeSuggestCommand(command)
		normalized := redact.Force(raw)
		glob := deriveAllowlistGlob(raw)
		if glob != "" && !globMatchesSource(glob, command) {
			continue
		}
		if glob != "" && deriveAllowlistGlob(normalized) != glob {
			glob = ""
		}
		pattern, kind := description, "class"
		if glob != "" {
			pattern, kind = glob, "glob"
		}
		if _, ok := existing[pattern]; ok {
			continue
		}
		key := kind + "\x00" + pattern
		p := byPattern[key]
		if p == nil {
			p = &allowlistProposal{Pattern: pattern, Kind: kind, Classes: map[string]struct{}{}}
			byPattern[key] = p
		}
		p.Count++
		p.Classes[description] = struct{}{}
		p.addExample(normalized)
	}
	out := make([]allowlistProposal, 0, len(byPattern))
	for _, p := range byPattern {
		if p.Count >= minCount {
			out = append(out, *p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Pattern < out[j].Pattern
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func parseApplyIndices(spec string, total int) ([]int, error) {
	var indices []int
	seen := map[int]struct{}{}
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(part, "%d", &n); err != nil {
			return nil, fmt.Errorf("invalid selection %q — expected numbers like 1,3", part)
		}
		if n < 1 || n > total {
			return nil, fmt.Errorf("selection %d out of range (1..%d)", n, total)
		}
		idx := n - 1
		if _, ok := seen[idx]; ok {
			continue
		}
		seen[idx] = struct{}{}
		indices = append(indices, idx)
	}
	if len(indices) == 0 {
		if total == 0 {
			return nil, fmt.Errorf("no proposals to apply (run without --apply first)")
		}
		return nil, fmt.Errorf("no valid selections in --apply")
	}
	return indices, nil
}

func loadPermanentAllowlist() map[string]struct{} {
	out := map[string]struct{}{}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return out
	}
	raw, ok := cfg.Get("command_allowlist")
	if !ok || raw == nil {
		return out
	}
	for _, p := range asStringList(raw) {
		p = strings.TrimSpace(p)
		if p != "" {
			out[p] = struct{}{}
		}
	}
	return out
}

func applyAllowlistProposals(proposals []allowlistProposal, indices []int) (map[string]struct{}, []string, error) {
	merged := loadPermanentAllowlist()
	applied := make([]string, 0, len(indices))
	for _, idx := range indices {
		pat := proposals[idx].Pattern
		merged[pat] = struct{}{}
		applied = append(applied, pat)
	}
	list := make([]any, 0, len(merged))
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		list = append(list, k)
	}
	if err := config.UpdateUserConfig(home.ConfigPath(), config.KV{Key: "command_allowlist", Value: list}); err != nil {
		return nil, nil, err
	}
	return merged, applied, nil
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
