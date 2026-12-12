package kanban

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// WorkerClaim identifies one dispatcher attempt. A run ID is always combined
// with the board, task and lock. No field selects a general-purpose SQLite path.
type WorkerClaim struct {
	Board     string `json:"board"`
	TaskID    string `json:"task_id"`
	RunID     int64  `json:"run_id"`
	ClaimLock string `json:"claim_lock"`
	DB        string `json:"db"`
}
type WorkerPlan struct {
	WorkerClaim
	Workspace, Assignee, Model, Provider, Reasoning, Branch, Tenant, Prompt string
	Skills                                                                  []string
	MaxRuntime, GoalMaxTurns                                                int
	Goal                                                                    bool
}
type WorkerResult struct {
	PID    int    `json:"pid"`
	Lock   string `json:"claim_lock"`
	Exit   int    `json:"exit_code"`
	Output string `json:"last_output"`
}

var errStaleClaim = errors.New("stale_kanban_claim")
var errInvalidClaim = errors.New("invalid_kanban_claim")

func (c WorkerClaim) RequestID() string {
	data, _ := json.Marshal([]any{c.Board, c.TaskID, c.RunID})
	return "kanban:" + string(data)
}
func (c WorkerClaim) Digest() string {
	data, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
func (c *WorkerClaim) CheckPath() error {
	slug, err := RequireSlug(c.Board)
	if err != nil || slug != c.Board || c.RunID <= 0 || strings.TrimSpace(c.ClaimLock) == "" || !filepath.IsLocal(c.TaskID) || strings.ContainsAny(c.TaskID, "/\\") || c.TaskID == "." {
		return errInvalidClaim
	}
	path := DBPath(slug)
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() {
		return errInvalidClaim
	}
	if slug != DefaultBoard {
		if info, e := os.Lstat(BoardDir(slug)); e != nil || !info.IsDir() || ReadMetadata(slug).Archived {
			return errInvalidClaim
		}
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return errInvalidClaim
	}
	if c.DB != "" {
		supplied, err := filepath.EvalSymlinks(c.DB)
		if err != nil || supplied != path {
			return errInvalidClaim
		}
	}
	c.DB = path
	return nil
}

func (c WorkerClaim) Open() (*sql.DB, error) {
	if err := c.CheckPath(); err != nil {
		return nil, err
	}
	db, _, err := connectAt(c.DB)
	return db, err
}

func (c WorkerClaim) live(db execQuerier) bool {
	var valid bool
	return db.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t JOIN task_runs r
 ON t.id=r.task_id AND t.current_run_id=r.id AND t.claim_lock=r.claim_lock
 WHERE t.id=? AND r.id=? AND t.claim_lock=? AND t.status='running' AND r.status='running' AND r.ended_at IS NULL)`, c.TaskID, c.RunID, c.ClaimLock).Scan(&valid) == nil && valid
}
func (c WorkerClaim) Plan(db *sql.DB, profile string) (WorkerPlan, error) {
	p := WorkerPlan{WorkerClaim: c}
	if !c.live(db) {
		return p, errStaleClaim
	}
	task, ok := GetTask(db, c.TaskID)
	if !ok || task.Assignee == nil {
		return p, errStaleClaim
	}
	h, err := home.ResolveProfileEnv(*task.Assignee)
	if err != nil || !samePath(h, profile) {
		return p, errors.New("profile_mismatch")
	}
	if task.WorkspacePath == nil || !filepath.IsAbs(*task.WorkspacePath) {
		return p, errInvalidClaim
	}
	if st, e := os.Stat(*task.WorkspacePath); e != nil || !st.IsDir() {
		return p, errInvalidClaim
	}
	p.Workspace = *task.WorkspacePath
	p.Assignee = *task.Assignee
	p.Model = strOr(task.ModelOverride, "")
	p.Provider = strOr(task.ProviderOverride, "")
	p.Branch = strOr(task.BranchName, "")
	p.Tenant = strOr(task.Tenant, "")
	p.Skills = slices.Clone(task.Skills)
	if retryStatusForRun(db, c.TaskID, &c.RunID) == "review" && !slices.Contains(p.Skills, "sdlc-review") {
		p.Skills = append(p.Skills, "sdlc-review")
	}
	err = db.QueryRow(`SELECT COALESCE(reasoning_effort,''),COALESCE(goal_mode,0),COALESCE(goal_max_turns,0),COALESCE(max_runtime_seconds,0)
 FROM tasks WHERE id=? AND current_run_id=? AND claim_lock=?`, c.TaskID, c.RunID, c.ClaimLock).Scan(&p.Reasoning, &p.Goal, &p.GoalMaxTurns, &p.MaxRuntime)
	if err != nil {
		return p, errStaleClaim
	}
	p.Prompt, err = BuildWorkerContext(db, c.TaskID)
	if err != nil {
		return p, errInvalidClaim
	}
	return p, nil
}

func (c WorkerClaim) mark(db *sql.DB, session, ownerDB string, bind bool) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	owner := latestEventPayload(tx, c.TaskID, "owner_admitted", &c.RunID)
	if owner != nil {
		if owner["request_id"] != c.RequestID() || owner["session_id"] != session || owner["db"] != ownerDB {
			return errStaleClaim
		}
		if !bind {
			return nil
		}
	} else if bind {
		return errStaleClaim
	}
	if !c.live(tx) {
		return errStaleClaim
	}
	if bind {
		if prior := latestEventPayload(tx, c.TaskID, "worker_bound", &c.RunID); prior != nil {
			return errStaleClaim
		}
		fingerprint := processFingerprint(os.Getpid())
		if fingerprint == "" {
			return errInvalidClaim
		}
		err = AppendEvent(tx, c.TaskID, "worker_bound", map[string]any{"pid": os.Getpid(), "claim_lock": c.ClaimLock, "started_at": fingerprint}, &c.RunID)
	} else {
		err = AppendEvent(tx, c.TaskID, "owner_admitted", map[string]any{"db": ownerDB, "session_id": session, "request_id": c.RequestID(), "pid": os.Getpid(), "birth": processFingerprint(os.Getpid())}, &c.RunID)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (c WorkerClaim) AdmitOwner(db *sql.DB, session, ownerDB string) error {
	return c.mark(db, session, ownerDB, false)
}
func (c WorkerClaim) BindWorker(db *sql.DB, session, ownerDB string) error {
	return c.mark(db, session, ownerDB, true)
}
func (c WorkerClaim) RecordResult(db *sql.DB, code int, output string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	bound := latestEventPayload(tx, c.TaskID, "worker_bound", &c.RunID)
	if bound["claim_lock"] != c.ClaimLock || fmt.Sprint(bound["pid"]) != fmt.Sprint(os.Getpid()) {
		return errStaleClaim
	}
	if existing := latestEventPayload(tx, c.TaskID, "worker_result", &c.RunID); existing != nil {
		return errStaleClaim
	}
	r := []rune(output)
	if len(r) > 500 {
		r = r[len(r)-500:]
	}
	if err := AppendEvent(tx, c.TaskID, "worker_result", map[string]any{"pid": os.Getpid(), "claim_lock": c.ClaimLock, "exit_code": code, "last_output": string(r)}, &c.RunID); err != nil {
		return err
	}
	return tx.Commit()
}

func (c WorkerClaim) Result(db *sql.DB) (WorkerResult, error) {
	var raw string
	var result WorkerResult
	err := db.QueryRow("SELECT payload FROM task_events WHERE run_id=? AND task_id=? AND kind='worker_result' ORDER BY id DESC LIMIT 1", c.RunID, c.TaskID).Scan(&raw)
	if err != nil {
		return result, err
	}
	if err = json.Unmarshal([]byte(raw), &result); err != nil || result.Lock != c.ClaimLock || result.PID <= 0 {
		return WorkerResult{}, errStaleClaim
	}
	return result, nil
}
