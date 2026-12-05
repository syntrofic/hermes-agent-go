package kanban

// SeverityOrder is official SEVERITY_ORDER (least → most urgent).
var SeverityOrder = []string{"warning", "error", "critical"}

// DiagnosticAction is official DiagnosticAction.
type DiagnosticAction struct {
	Kind      string         `json:"kind"`
	Label     string         `json:"label"`
	Payload   map[string]any `json:"payload"`
	Suggested bool           `json:"suggested"`
}

// Diagnostic is official Diagnostic.
type Diagnostic struct {
	Kind        string             `json:"kind"`
	Severity    string             `json:"severity"`
	Title       string             `json:"title"`
	Detail      string             `json:"detail"`
	Actions     []DiagnosticAction `json:"actions"`
	FirstSeenAt int64              `json:"first_seen_at"`
	LastSeenAt  int64              `json:"last_seen_at"`
	Count       int                `json:"count"`
	RunID       any                `json:"run_id"`
	Data        map[string]any     `json:"data"`
}

// DiagTask carries the task fields diagnostics rules need (superset of list Task).
type DiagTask struct {
	Task
	ConsecutiveFailures int
	ClaimLock           *string
	ClaimExpires        *int64
	LastHeartbeatAt     *int64
	WorkerPID           *int64
	WorkerStartedAt     any
	CurrentRunID        *int64
	SpawnFailures       int // legacy
	LastSpawnError      *string
}

// GraphNode is one parent/child entry in task_graph_context.
type GraphNode struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

// TaskGraph is official task_graph_context shape.
type TaskGraph struct {
	Parents  []GraphNode `json:"parents"`
	Children []GraphNode `json:"children"`
}

// DiagConfig is DEFAULT_CONFIG merged with optional overrides.
type DiagConfig map[string]any

// DefaultDiagConfig is official kanban_diagnostics.DEFAULT_CONFIG.
func DefaultDiagConfig() DiagConfig {
	return DiagConfig{
		"failure_threshold":           2,
		"spawn_failure_threshold":     2,
		"crash_threshold":             2,
		"blocked_stale_hours":         24.0,
		"stranded_threshold_seconds":  30 * 60,
		"stale_running_grace_seconds": 60 * 60,
		"block_cycle_threshold":       3,
		"block_cycle_window_seconds":  float64(24 * 3600),
	}
}

// DiagOpts are hermes kanban diagnostics filters.
type DiagOpts struct {
	JSON     bool
	Severity string // warning|error|critical floor; empty = all
	TaskID   string // optional one-task mode
	Now      int64  // 0 = time.Now
	Config   DiagConfig
}

// TaskDiagBundle is one JSON / text row.
type TaskDiagBundle struct {
	TaskID      string       `json:"task_id"`
	Title       string       `json:"title,omitempty"`
	Status      string       `json:"status,omitempty"`
	Assignee    *string      `json:"assignee"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}
