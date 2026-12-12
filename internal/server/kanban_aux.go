package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func (k *kanbanRequest) triage() {
	var body struct{ Author string }
	if !k.decode(&body) {
		return
	}
	call := func(_ context.Context, task, system, user string, maxTokens int, timeout time.Duration) (string, error) {
		temperature := 0.3
		result, err := auxclient.Call(k.r.Context(), auxclient.CallOpts{ResolveOpts: auxclient.ResolveOpts{Task: task}, System: system, User: user, MaxTokens: &maxTokens, Temperature: &temperature, Timeout: timeout})
		return result.Content, err
	}
	if strings.HasSuffix(k.r.URL.Path, "/specify") {
		k.send(kanban.SpecifyTask(k.db, k.id, body.Author, call, 0))
		return
	}
	out := kanban.DecomposeTask(k.db, k.id, body.Author, call, 0)
	if out.ChildIDs == nil {
		out.ChildIDs = []string{}
	}
	k.send(kbRow{"ok": out.OK, "task_id": out.TaskID, "reason": out.Reason, "fanout": out.Fanout, "child_ids": out.ChildIDs, "new_title": out.NewTitle})
}

func kbCap(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}
func (k *kanbanRequest) estimate() {
	var body struct{ Title, Body string }
	if k.id != "" {
		task, ok := kanban.GetTask(k.db, k.id)
		if !ok {
			k.fail(404, "task "+k.id+" not found")
			return
		}
		body.Title = task.Title
		if task.Body != nil {
			body.Body = *task.Body
		}
	} else if !k.decode(&body) {
		return
	}
	failure := func(reason string) { k.send(kbRow{"ok": false, "reason": reason}) }
	title, detail := kbCap(body.Title, 400), kbCap(body.Body, 4000)
	if title == "" {
		failure("a title is required to estimate")
		return
	}
	if detail == "" {
		detail = "(none)"
	}
	user := fmt.Sprintf("Title: %s\n\nDescription:\n%s", title, detail)
	temp, maxTokens := 0.0, 300
	out, err := auxclient.Call(k.r.Context(), auxclient.CallOpts{ResolveOpts: auxclient.ResolveOpts{Task: "kanban_estimator"}, System: kanban.Dashboard.Estimate, User: user, MaxTokens: &maxTokens, Temperature: &temp, Timeout: time.Minute})
	if err != nil {
		if out.Model == "" {
			failure("LLM error: AuxiliaryClientUnavailable")
		} else {
			failure("LLM error: APIError")
		}
		return
	}
	raw := strings.TrimSpace(out.Content)
	if first, last := strings.IndexByte(raw, '{'), strings.LastIndexByte(raw, '}'); first > 0 && first < last {
		raw = raw[first : last+1]
	}
	var value kbRow
	if json.Unmarshal([]byte(raw), &value) != nil || len(value) == 0 {
		failure("could not parse an estimate from the model")
		return
	}
	var complexity, rationale any
	if c := strings.ToUpper(kbText(value["complexity"])); c == "S" || c == "M" || c == "L" {
		complexity = c
	}
	if reason := kbText(value["rationale"]); reason != "" {
		rationale = reason
	}
	count := 0
	switch raw := value["est_tokens"].(type) {
	case float64:
		count = int(raw)
	case string:
		count, _ = strconv.Atoi(strings.TrimSpace(raw))
	}
	k.send(kbRow{"ok": true, "est_tokens": count, "complexity": complexity, "rationale": rationale, "model": out.Model})
}
