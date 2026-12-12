package kanban

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

const specifySystemPrompt = `You are the Kanban triage specifier for the Hermes Agent board.
A user dropped a rough idea into the Triage column. Your job is to turn it
into a concrete, actionable task spec that an autonomous worker can pick up
and execute without further clarification.

Output a single JSON object with exactly two keys:

  {
    "title": "<tightened task title, <= 80 chars, imperative voice>",
    "body":  "<multi-line spec, see structure below>"
  }

The body MUST include these sections, each prefixed with a bold markdown
heading, in this order:

  **Goal** — one sentence, user-facing outcome.
  **Approach** — 2-5 bullets on how a worker should tackle it.
  **Acceptance criteria** — checklist of concrete, verifiable conditions.
  **Out of scope** — short list of things NOT to touch (omit if nothing
      obvious; never invent scope creep).

Rules:
  - Keep the tightened title close in meaning to the original idea — do
    NOT invent a different project.
  - If the original idea is already detailed, preserve its substance and
    just reformat into the sections above.
  - Never add invented requirements the user didn't hint at.
  - No preamble, no closing remarks, no code fences around the JSON.
  - Output only the JSON object and nothing else.
`

const specifyUserTemplate = `Task id: %s
Current title: %s
Current body:
%s
`

// SpecifyOutcome is official SpecifyOutcome.
type SpecifyOutcome struct {
	TaskID   string  `json:"task_id"`
	OK       bool    `json:"ok"`
	Reason   string  `json:"reason"`
	NewTitle *string `json:"new_title"`
}

// AuxCaller is the LLM oneshot used by specify/decompose (tests inject).
type AuxCaller func(ctx context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error)

// SpecifyAuxCall is the production hook; CLI sets it to auxclient.Call wrapper.
var SpecifyAuxCall AuxCaller

var fenceRE = regexp.MustCompile(`(?i)^\s*` + "```" + `(?:json)?\s*|\s*` + "```" + `\s*$`)

func truncatePrompt(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit-1] + "…"
}

func extractJSONBlob(raw string) map[string]any {
	if raw == "" {
		return nil
	}
	stripped := fenceRE.ReplaceAllString(strings.TrimSpace(raw), "")
	first := strings.Index(stripped, "{")
	last := strings.LastIndex(stripped, "}")
	if first < 0 || last < 0 || last <= first {
		return nil
	}
	var v any
	if err := json.Unmarshal([]byte(stripped[first:last+1]), &v); err != nil {
		return nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	return m
}

func nonblank(v any) *string {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// SpecifyTask is official specify_task.
func SpecifyTask(db *sql.DB, taskID string, author string, call AuxCaller, timeout time.Duration) SpecifyOutcome {
	taskID = strings.TrimSpace(taskID)
	var title string
	var body sql.NullString
	var status string
	err := db.QueryRow(`SELECT title, body, status FROM tasks WHERE id = ?`, taskID).Scan(&title, &body, &status)
	if err == sql.ErrNoRows {
		return SpecifyOutcome{TaskID: taskID, Reason: "unknown task id"}
	}
	if err != nil {
		return SpecifyOutcome{TaskID: taskID, Reason: err.Error()}
	}
	if status != "triage" {
		return SpecifyOutcome{TaskID: taskID, Reason: fmt.Sprintf("task is not in triage (status=%s)", pyRepr(status))}
	}
	bodyText := "(no body)"
	if body.Valid && body.String != "" {
		bodyText = body.String
	}
	user := fmt.Sprintf(specifyUserTemplate, taskID, truncatePrompt(title, 400), truncatePrompt(bodyText, 4000))
	if call == nil {
		call = SpecifyAuxCall
	}
	if call == nil {
		return SpecifyOutcome{TaskID: taskID, Reason: "LLM error: AuxiliaryClientUnavailable"}
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	raw, err := call(context.Background(), "triage_specifier", specifySystemPrompt, user, 6000, timeout)
	if err != nil {
		return SpecifyOutcome{TaskID: taskID, Reason: "LLM error: " + auxErrClass(err)}
	}
	raw = strings.TrimSpace(raw)
	parsed := extractJSONBlob(raw)
	var newTitle, newBody *string
	if parsed == nil {
		if raw == "" {
			return SpecifyOutcome{TaskID: taskID, Reason: "LLM returned an empty response"}
		}
		newBody = &raw
	} else {
		newTitle = nonblank(parsed["title"])
		if newTitle != nil {
			t := strings.TrimSpace(*newTitle)
			newTitle = &t
		}
		newBody = nonblank(parsed["body"])
		if newTitle == nil && newBody == nil {
			return SpecifyOutcome{TaskID: taskID, Reason: "LLM response missing title and body"}
		}
	}
	if author == "" {
		author = ProfileAuthor()
		if author == "" {
			author = os.Getenv("USER")
		}
		if author == "" {
			author = "specifier"
		}
	}
	ok, err := SpecifyTriageTask(db, taskID, newTitle, newBody, nil, &author)
	if err != nil {
		return SpecifyOutcome{TaskID: taskID, Reason: err.Error()}
	}
	if !ok {
		return SpecifyOutcome{TaskID: taskID, Reason: "task moved out of triage before promotion"}
	}
	return SpecifyOutcome{TaskID: taskID, OK: true, Reason: "specified", NewTitle: newTitle}
}

func auxErrClass(err error) string {
	if err == nil {
		return "Error"
	}
	// Match official type(exc).__name__ for the common no-credentials path.
	msg := err.Error()
	if errors.Is(err, errAuxUnavailable) ||
		strings.Contains(msg, "AuxiliaryClientUnavailable") ||
		strings.Contains(msg, "no LLM provider") ||
		strings.Contains(msg, "No LLM provider") ||
		strings.Contains(msg, "not configured") ||
		strings.Contains(msg, "credentials") ||
		strings.Contains(msg, "API key") ||
		strings.Contains(msg, "not implemented") {
		return "AuxiliaryClientUnavailable"
	}
	// Use a stable short class-like token (not the full message).
	return "Error"
}

var errAuxUnavailable = errors.New("AuxiliaryClientUnavailable")
