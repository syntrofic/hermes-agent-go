package tools

import "context"

// SubagentTask is one normalized child for DelegateTask spawn.
type SubagentTask struct {
	Index         int
	Goal          string
	Context       string
	MaxIterations int
}

// SubagentResult is the parent-visible entry subset (official _build_result_entry).
type SubagentResult struct {
	Summary         string
	Status          string // completed | failed | interrupted | timeout
	ExitReason      string
	APICalls        int
	DurationSeconds float64
	Error           string
	Truncated       bool
	Model           string
}

// SubagentRunner runs one child synchronously. Injected by the agent loop;
// nil means no parent agent context (official refusal).
type SubagentRunner func(ctx context.Context, task SubagentTask) SubagentResult
