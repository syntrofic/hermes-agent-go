package kanban

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

const decomposeSystemPrompt = `You are the Kanban decomposer for the Hermes Agent board.

A user dropped a rough idea into the Triage column. Your job is to break it
into a small graph of concrete child tasks and route each one to the best-
matching profile from the available roster.

You will be given:
  - The original task title and body
  - The list of available profiles (each with name + description)
  - The fallback "default_assignee" used when no profile fits

Output a single JSON object with this exact shape:

  {
    "fanout": true,
    "rationale": "<one sentence on why this decomposition>",
    "tasks": [
      {
        "title": "<concrete task title, imperative voice, <= 80 chars>",
        "body":  "<detailed spec for the worker on this child task>",
        "assignee": "<profile name from the roster, or null for default>",
        "parents": [<int>, ...]
      },
      ...
    ]
  }

Rules:
  - "parents" is a list of INDICES (0-based) into this same "tasks" list,
    expressing actual data dependencies. Tasks with no parents run in
    PARALLEL. Tasks with parents wait until every parent completes.
  - Prefer parallelism. If two tasks can be done independently, give
    them no parents so the dispatcher fans them out at once.
  - Use 2-6 tasks for normal work. Don't create 20 tiny tasks. Don't
    cram everything into 1 task.
  - Pick assignees from the roster by matching the task to the profile's
    DESCRIPTION (not just the name). When nothing matches well, use null
    and the system will route to the default_assignee.
  - Each child task body is what a fresh worker will read with no other
    context — be specific about goal, approach, and acceptance criteria.

When the task is genuinely a single unit of work (no useful decomposition),
return:

  {
    "fanout": false,
    "rationale": "<one sentence>",
    "title": "<tightened title>",
    "body":  "<concrete spec for a single worker>",
    "assignee": "<profile name from the roster, or null for default>"
  }

In that case the task stays as one work item, just with a tightened spec and
a concrete assignee. If no profile fits, use null and the system will route to
the default_assignee.

No preamble, no closing remarks, no code fences. Output only the JSON object.
`

const decomposeUserTemplate = `Task id: %s
Title: %s
Body:
%s

Available profiles (assignees you may pick from):
%s

Default assignee (used when no profile fits a task): %s
`

// DecomposeOutcome is official DecomposeOutcome.
type DecomposeOutcome struct {
	TaskID   string
	OK       bool
	Reason   string
	Fanout   bool
	ChildIDs []string
	NewTitle *string
}

type rosterEntry struct {
	Name           string
	Description    string
	HasDescription bool
}

type decomposeRouting struct {
	Orchestrator    string
	DefaultAssignee string
	AutoPromote     bool
	Roster          []rosterEntry
	ValidNames      map[string]bool
}

// DecomposeAuxCall is the production hook for decompose (shares AuxCaller type with specify).
var DecomposeAuxCall AuxCaller

// DecomposeTask is official decompose_task.
func DecomposeTask(db *sql.DB, taskID string, author string, call AuxCaller, timeout time.Duration) DecomposeOutcome {
	taskID = strings.TrimSpace(taskID)
	var title string
	var body sql.NullString
	var status string
	var assignee sql.NullString
	err := db.QueryRow(`SELECT title, body, status, assignee FROM tasks WHERE id = ?`, taskID).Scan(&title, &body, &status, &assignee)
	if err == sql.ErrNoRows {
		return DecomposeOutcome{TaskID: taskID, Reason: "unknown task id"}
	}
	if err != nil {
		return DecomposeOutcome{TaskID: taskID, Reason: err.Error()}
	}
	if status != "triage" {
		return DecomposeOutcome{TaskID: taskID, Reason: fmt.Sprintf("task is not in triage (status=%s)", pyRepr(status))}
	}

	rootAssignee := ""
	if assignee.Valid {
		rootAssignee = assignee.String
	}
	routing := loadDecomposeRouting(rootAssignee)

	bodyText := "(no body)"
	if body.Valid && body.String != "" {
		bodyText = body.String
	}
	user := fmt.Sprintf(
		decomposeUserTemplate,
		taskID,
		truncatePrompt(title, 400),
		truncatePrompt(bodyText, 4000),
		formatRoster(routing.Roster),
		routing.DefaultAssignee,
	)

	if call == nil {
		call = DecomposeAuxCall
		if call == nil {
			call = SpecifyAuxCall
		}
	}
	if call == nil {
		return DecomposeOutcome{TaskID: taskID, Reason: "LLM error: AuxiliaryClientUnavailable"}
	}
	if timeout <= 0 {
		timeout = 180 * time.Second
	}
	raw, err := call(context.Background(), "kanban_decomposer", decomposeSystemPrompt, user, 4000, timeout)
	if err != nil {
		return DecomposeOutcome{TaskID: taskID, Reason: "LLM error: " + auxErrClass(err)}
	}
	parsed := extractJSONBlob(raw)
	if parsed == nil {
		return DecomposeOutcome{TaskID: taskID, Reason: "LLM returned malformed JSON"}
	}

	if author == "" {
		author = ProfileAuthor()
		if author == "" {
			author = os.Getenv("USER")
		}
		if author == "" {
			author = "decomposer"
		}
	}

	if !pyTruthy(parsed["fanout"]) {
		return applyDecomposeSingle(db, taskID, rootAssignee, parsed, routing, author)
	}
	return applyDecomposeFanout(db, taskID, parsed, routing, author)
}

func applyDecomposeSingle(db *sql.DB, taskID, rootAssignee string, parsed map[string]any, routing decomposeRouting, author string) DecomposeOutcome {
	titleVal, bodyVal := titleBodyFromParsed(parsed)
	var assigneeVal *string
	if rootAssignee == "" {
		a := normalizeAssigneeChoice(parsed["assignee"], routing.DefaultAssignee, routing.ValidNames)
		assigneeVal = &a
	}
	if titleVal == nil && bodyVal == nil {
		return DecomposeOutcome{TaskID: taskID, Reason: "decomposer returned fanout=false with no title/body"}
	}
	ok, err := SpecifyTriageTask(db, taskID, titleVal, bodyVal, assigneeVal, &author)
	if err != nil {
		return DecomposeOutcome{TaskID: taskID, Reason: err.Error()}
	}
	if !ok {
		return DecomposeOutcome{TaskID: taskID, Reason: "task moved out of triage before promotion"}
	}
	return DecomposeOutcome{TaskID: taskID, OK: true, Reason: "single task (no fanout)", Fanout: false, NewTitle: titleVal}
}

func applyDecomposeFanout(db *sql.DB, taskID string, parsed map[string]any, routing decomposeRouting, author string) DecomposeOutcome {
	rawTasks, _ := parsed["tasks"].([]any)
	if len(rawTasks) == 0 {
		return DecomposeOutcome{TaskID: taskID, Reason: "decomposer returned fanout=true with empty tasks list"}
	}
	children, reason := cleanDecomposeChildren(taskID, rawTasks, routing)
	if reason != "" {
		return DecomposeOutcome{TaskID: taskID, Reason: reason}
	}
	orch := routing.Orchestrator
	childIDs, err := DecomposeTriageTask(db, taskID, &orch, children, author, routing.AutoPromote)
	if err != nil {
		if strings.Contains(err.Error(), "cyclic") || strings.Contains(err.Error(), "child[") || strings.Contains(err.Error(), "title is required") {
			return DecomposeOutcome{TaskID: taskID, Reason: "DB rejected graph: " + err.Error()}
		}
		return DecomposeOutcome{TaskID: taskID, Reason: "DB error: " + errClassName(err)}
	}
	if childIDs == nil {
		return DecomposeOutcome{TaskID: taskID, Reason: "task already decomposed or moved out of triage"}
	}
	return DecomposeOutcome{
		TaskID: taskID, OK: true,
		Reason: fmt.Sprintf("decomposed into %d children", len(childIDs)),
		Fanout: true, ChildIDs: childIDs,
	}
}

func cleanDecomposeChildren(taskID string, rawTasks []any, routing decomposeRouting) ([]DecomposeChildSpec, string) {
	children := make([]DecomposeChildSpec, 0, len(rawTasks))
	for idx, entry := range rawTasks {
		m, ok := entry.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("tasks[%d] is not an object", idx)
		}
		title, ok := m["title"].(string)
		if !ok || strings.TrimSpace(title) == "" {
			return nil, fmt.Sprintf("tasks[%d].title is missing or empty", idx)
		}
		body := ""
		if b, ok := m["body"].(string); ok {
			body = strings.TrimSpace(b)
		}
		chosen := normalizeAssigneeChoice(m["assignee"], routing.DefaultAssignee, routing.ValidNames)
		parents := []int{}
		if rawParents, ok := m["parents"].([]any); ok {
			for _, p := range rawParents {
				switch v := p.(type) {
				case float64:
					pi := int(v)
					if float64(pi) == v && pi >= 0 && pi < len(rawTasks) && pi != idx {
						parents = append(parents, pi)
					}
				case int:
					if v >= 0 && v < len(rawTasks) && v != idx {
						parents = append(parents, v)
					}
				}
			}
		}
		title = strings.TrimSpace(title)
		if len(title) > 200 {
			title = title[:200]
		}
		children = append(children, DecomposeChildSpec{
			Title: title, Body: body, Assignee: chosen, Parents: parents,
		})
	}
	_ = taskID
	return children, ""
}

func titleBodyFromParsed(parsed map[string]any) (*string, *string) {
	title := nonblank(parsed["title"])
	if title != nil {
		t := strings.TrimSpace(*title)
		title = &t
	}
	body := nonblank(parsed["body"])
	return title, body
}

func normalizeAssigneeChoice(assignee any, defaultAssignee string, valid map[string]bool) string {
	s, ok := assignee.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return defaultAssignee
	}
	chosen := strings.TrimSpace(s)
	if valid[chosen] {
		return chosen
	}
	return defaultAssignee
}

func loadDecomposeRouting(rootAssignee string) decomposeRouting {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil {
		cfg = nil
	}
	roster, valid := buildRoster()
	autoPromote := true
	if cfg != nil {
		if raw, ok := cfg.Get("kanban"); ok {
			if km, ok := raw.(*pyval.Map); ok {
				if v, ok := km.Get("auto_promote_children"); ok {
					autoPromote = pyTruthy(v)
				}
			}
		}
	}
	return decomposeRouting{
		Orchestrator:    resolveProfileFromCfg(cfg, "orchestrator_profile", rootAssignee),
		DefaultAssignee: resolveProfileFromCfg(cfg, "default_assignee", rootAssignee),
		AutoPromote:     autoPromote,
		Roster:          roster,
		ValidNames:      valid,
	}
}

func resolveProfileFromCfg(cfg *pyval.Map, key, fallback string) string {
	explicit := ""
	if cfg != nil {
		if raw, ok := cfg.Get("kanban"); ok {
			if km, ok := raw.(*pyval.Map); ok {
				if v, ok := km.Get(key); ok {
					if s, ok := v.(string); ok {
						explicit = strings.TrimSpace(s)
					}
				}
			}
		}
	}
	for _, candidate := range []string{explicit, strings.TrimSpace(fallback)} {
		if candidate != "" && profileExistsHere(candidate) {
			return candidate
		}
	}
	if name := activeProfileName(); name != "" {
		return name
	}
	return "default"
}

func buildRoster() ([]rosterEntry, map[string]bool) {
	names := ListProfilesOnDisk()
	valid := map[string]bool{}
	roster := make([]rosterEntry, 0, len(names))
	for _, name := range names {
		valid[name] = true
		desc := readProfileDescription(name)
		has := desc != ""
		if !has {
			desc = fmt.Sprintf("(no description; profile named %q)", name)
		}
		roster = append(roster, rosterEntry{Name: name, Description: desc, HasDescription: has})
	}
	return roster, valid
}

func formatRoster(roster []rosterEntry) string {
	if len(roster) == 0 {
		return "  (no profiles installed — decomposer cannot route work)"
	}
	var b strings.Builder
	for i, e := range roster {
		if i > 0 {
			b.WriteByte('\n')
		}
		warn := ""
		if !e.HasDescription {
			warn = " ⚠ undescribed"
		}
		fmt.Fprintf(&b, "  - %s%s: %s", e.Name, warn, e.Description)
	}
	return b.String()
}

func readProfileDescription(name string) string {
	dir := home.DefaultRoot()
	if name != "default" {
		dir = filepath.Join(home.DefaultRoot(), "profiles", name)
	}
	b, err := os.ReadFile(filepath.Join(dir, "profile.yaml"))
	if err != nil {
		return ""
	}
	var m map[string]any
	if yaml.Unmarshal(b, &m) != nil || m == nil {
		return ""
	}
	if s, ok := m["description"].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func pyTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	case int:
		return t != 0
	case int64:
		return t != 0
	default:
		return true
	}
}

func errClassName(err error) string {
	if err == nil {
		return "Error"
	}
	return "Error"
}
