package store

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

//go:embed session_schema_history.json
var schemaHistory []byte

var (
	knownRecoveryID = regexp.MustCompile(`^(?:\d{8}_\d{6}_|(?:cron_[A-Za-z0-9][A-Za-z0-9._-]*_\d{8}_\d{6}|bg_(?:\d{6}_)?[0-9a-f]{6}|room_[0-9a-f]{32}|api_\d{9,}_[0-9a-f]{8}|api-[0-9a-f]{16}|run_[0-9a-f]{32}|[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12})$)`)
	recoverySource  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	recoveryToken   = regexp.MustCompile(`^[a-z][a-z0-9_.:-]*$`)
	recoveryRoute   = regexp.MustCompile(`^agent:[^:]+:`)
	recoveryPrice   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)
	recoveryHash    = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func historicalSchemas(table string) [][]string {
	var history map[string]struct {
		Base  []string
		Edits [][][]string
	}
	if err := json.Unmarshal(schemaHistory, &history); err != nil {
		panic(err)
	}
	h := history[table]
	cols := slices.Clone(h.Base)
	snapshots := [][]string{slices.Clone(cols)}
	for _, changes := range h.Edits {
		for _, edit := range changes {
			if edit[0] == "-" {
				pos := slices.Index(cols, edit[1])
				cols = slices.Delete(cols, pos, pos+1)
			} else {
				pos := slices.Index(cols, edit[2]) + 1
				cols = slices.Insert(cols, pos, edit[1])
			}
		}
		snapshots = append(snapshots, slices.Clone(cols))
	}
	return snapshots
}

func lostSourceIndex(cells []any) int {
	for _, i := range []int{1, 3} {
		if len(cells) <= i {
			continue
		}
		value, _ := cells[i].(string)
		if !recoverySource.MatchString(value) {
			continue
		}
		if i == 3 {
			for _, v := range cells[1:3] {
				if _, ok := v.(int64); v != nil && !ok {
					return -1
				}
			}
		}
		return i
	}
	return -1
}

func lostTable(cells []any) string {
	if len(cells) < 3 {
		return ""
	}
	sid, _ := cells[1].(string)
	if cells[0] == nil && sid != "" {
		switch cells[2] {
		case "user", "assistant", "tool", "system":
			return "messages"
		}
	}
	id, _ := cells[0].(string)
	if !knownRecoveryID.MatchString(id) {
		return ""
	}
	if len(cells) == 18 && sid != "" {
		return "session_model_usage"
	}
	if len(cells) >= 14 && lostSourceIndex(cells) >= 0 {
		return "sessions"
	}
	return ""
}

func lostEpoch(value any) bool {
	switch n := value.(type) {
	case int64:
		return n >= 1e9 && n <= 4e9
	case float64:
		return n >= 1e9 && n <= 4e9
	}
	return false
}

type lostEvidence struct {
	kind      string
	columns   []string
	types     map[string]string
	required  map[string]any
	widths    map[int]bool
	samples   []map[any]bool
	populated map[int][][]bool
}

func gatherEvidence(db *sql.DB, kind string) (*lostEvidence, error) {
	e := &lostEvidence{kind: kind, types: map[string]string{}, required: map[string]any{}, widths: map[int]bool{}, populated: map[int][][]bool{}}
	rows, err := db.Query(`SELECT name,type,"notnull",dflt_value FROM pragma_table_info(?) ORDER BY cid`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, datatype string
		var required bool
		var def sql.NullString
		if err := rows.Scan(&name, &datatype, &required, &def); err != nil {
			return nil, err
		}
		e.columns = append(e.columns, name)
		e.types[name] = strings.ToUpper(datatype)
		if required && !slices.Contains([]string{"id", "session_id", "source", "role", "model"}, name) {
			switch {
			case def.Valid:
				e.required[name] = strings.Trim(def.String, "'")
			case datatype == "TEXT":
				e.required[name] = ""
			default:
				e.required[name] = 0
			}
		}
	}
	return e, rows.Err()
}

func (e *lostEvidence) add(cells []any) {
	e.widths[len(cells)] = true
	for len(e.samples) < len(cells) {
		e.samples = append(e.samples, map[any]bool{})
	}
	var occupied []bool
	if e.kind == "sessions" {
		occupied = make([]bool, len(cells))
	}
	for i, value := range cells {
		if value == nil {
			continue
		}
		if occupied != nil {
			occupied[i] = true
		}
		if len(e.samples[i]) >= 512 {
			continue
		}
		if text, ok := value.(string); ok && len(text) > 2048 {
			value = strings.Clone(text[:2048])
		}
		// A blob never satisfies a text, integer, or real affinity.
		if _, ok := value.([]byte); ok {
			value = struct{}{}
		}
		e.samples[i][value] = true
	}
	if occupied != nil {
		e.populated[len(cells)] = append(e.populated[len(cells)], occupied)
	}
}

func (e *lostEvidence) fits(name string, value any) bool {
	text, isText := value.(string)
	switch e.kind + "." + name {
	case "sessions.id":
		if !knownRecoveryID.MatchString(text) {
			return false
		}
	case "sessions.source":
		if !recoverySource.MatchString(text) {
			return false
		}
	case "sessions.started_at", "messages.timestamp":
		if !lostEpoch(value) {
			return false
		}
	case "messages.role":
		if !slices.Contains([]string{"user", "assistant", "tool", "system"}, text) {
			return false
		}
	case "messages.session_id", "session_model_usage.session_id", "session_model_usage.model":
		if text == "" {
			return false
		}
	}
	switch e.types[name] {
	case "INTEGER":
		_, ok := value.(int64)
		return ok
	case "REAL":
		_, ok := value.(float64)
		return ok
	case "TEXT":
		if !isText {
			return false
		}
	default:
		return true
	}
	switch name {
	case "session_key":
		return recoveryRoute.MatchString(text)
	case "chat_type", "end_reason", "cost_status", "cost_source", "billing_mode", "last_activity_provenance", "handoff_platform", "effect_disposition", "finish_reason", "display_kind":
		return recoveryToken.MatchString(text) || e.kind == "session_model_usage" && text == ""
	case "pricing_version":
		return recoveryPrice.MatchString(text)
	case "title_source":
		return text == "derived" || text == "llm" || text == "user"
	case "handoff_state":
		return slices.Contains([]string{"pending", "running", "completed", "failed"}, text)
	case "parent_session_id":
		return knownRecoveryID.MatchString(text)
	case "system_prompt_hash":
		return recoveryHash.MatchString(text)
	case "model_config", "origin_json", "tool_calls", "reasoning_details", "codex_reasoning_items", "codex_message_items", "api_content", "display_metadata":
		return strings.HasPrefix(text, "{") || strings.HasPrefix(text, "[") || e.kind == "messages" && text == ""
	case "cwd", "git_repo_root":
		return strings.HasPrefix(text, "/") || strings.HasPrefix(text, "~") || len(text) > 1 && text[1] == ':'
	case "billing_base_url":
		return strings.Contains(text, "://") || e.kind == "session_model_usage" && text == ""
	}
	return true
}

// inferLayouts considers both freshly declared table layouts and actual
// ALTER TABLE upgrades, which append columns and retain retired ones. Only
// positions common to every surviving candidate are used for a given width.
func (e *lostEvidence) inferLayouts() map[int][]string {
	resolved := map[int][]string{}
	if len(e.widths) == 0 {
		return resolved
	}
	snapshots := historicalSchemas(e.kind)
	type entry struct {
		layout  []string
		version int
	}
	seen := map[string]int{}
	verdict := map[string]bool{}
	var frontier []entry
	consider := func(layout []string, from, version int) {
		if len(layout) > len(e.samples) {
			return
		}
		key := strings.Join(layout, "\x00")
		if old, ok := seen[key]; ok && old <= version {
			return
		}
		for i := from; i < len(layout); i++ {
			name := layout[i]
			cacheKey := fmt.Sprintf("%d/%s", i, name)
			pass, ok := verdict[cacheKey]
			if !ok {
				pass = true
				for sample := range e.samples[i] {
					if !e.fits(name, sample) {
						pass = false
						break
					}
				}
				verdict[cacheKey] = pass
			}
			if !pass {
				return
			}
		}
		if rows := e.populated[len(layout)]; len(rows) > 0 {
			state, failure := slices.Index(layout, "handoff_state"), slices.Index(layout, "handoff_error")
			if state >= 0 && failure >= 0 {
				for _, row := range rows {
					if row[failure] && !row[state] {
						return
					}
				}
			}
		}
		seen[key] = version
		if len(layout) < len(e.samples) {
			frontier = append(frontier, entry{layout, version})
		}
		if !e.widths[len(layout)] {
			return
		}
		if prior := resolved[len(layout)]; prior != nil {
			for i, name := range layout {
				if name != prior[i] {
					prior[i] = ""
				}
			}
		} else {
			resolved[len(layout)] = slices.Clone(layout)
		}
	}
	for i, layout := range snapshots {
		consider(layout, 0, i)
	}
	for len(frontier) != 0 {
		current := frontier
		frontier = nil
		for _, parent := range current {
			have := map[string]bool{}
			for _, name := range parent.layout {
				have[name] = true
			}
			for i := parent.version + 1; i < len(snapshots); i++ {
				var extra []string
				for _, name := range snapshots[i] {
					if !have[name] {
						extra = append(extra, name)
					}
				}
				if len(extra) == 0 || len(parent.layout)+len(extra) > len(e.samples) {
					continue
				}
				consider(slices.Concat(parent.layout, extra), len(parent.layout), i)
			}
		}
	}
	return resolved
}
