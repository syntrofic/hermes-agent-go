package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// DispatchResult is official DispatchResult for one dispatch_once tick.
type DispatchResult struct {
	Reclaimed               int
	Promoted                int
	ReconciledOrphans       []string
	ReapedTerminalWorkers   []string
	Spawned                 []SpawnedRow
	SkippedUnassigned       []string
	AutoAssignedDefault     []string
	SkippedNonspawnable     []string
	SkippedPerProfileCapped []PerProfileCap
	Crashed                 []string
	AutoBlocked             []string
	TimedOut                []string
	Stale                   []string
	RespawnGuarded          []RespawnGuard
	RateLimited             []string
	SkippedLocked           bool
	MemoryPressure          *string
}

// SpawnedRow is (task_id, assignee, workspace).
type SpawnedRow struct {
	TaskID    string
	Assignee  string
	Workspace string
}

// PerProfileCap is (task_id, assignee, current).
type PerProfileCap struct {
	TaskID   string
	Assignee string
	Current  int
}

// RespawnGuard is (task_id, reason).
type RespawnGuard struct {
	TaskID string
	Reason string
}

// DispatchOnceOpts are dispatch_once kwargs used by the CLI.
type DispatchOnceOpts struct {
	DryRun                  bool
	MaxSpawn                *int
	MaxInProgress           *int
	FailureLimit            int
	DefaultAssignee         *string
	MaxInProgressPerProfile *int
	StaleTimeoutSeconds     int
	ReconcileOrphans        bool
	Board                   string
	DisableReviewDispatch   bool // when true, skip review lane (official default: enabled)
	ClaimTTLSeconds         *int
	Spawn                   SpawnFn // optional injectable spawn; nil → DefaultSpawnFn / stub / hermes
}

// DispatchOnce is official dispatch_once (board .dispatch.lock + locked tick).
func DispatchOnce(db *sql.DB, opts DispatchOnceOpts) (DispatchResult, error) {
	if estop.Engaged(home.Dir()) {
		return DispatchResult{}, nil
	}
	if opts.FailureLimit <= 0 {
		opts.FailureLimit = DefaultFailureLimit
	}
	slug := opts.Board
	if slug == "" {
		slug = CurrentBoard()
	}
	path := DBPath(slug)
	held, unlock, err := tryDispatchTickLock(path)
	if err != nil {
		// degrade: proceed unguarded
		held = true
	}
	defer unlock()
	if !held {
		return DispatchResult{SkippedLocked: true}, nil
	}
	return dispatchOnceLocked(db, opts)
}

func tryDispatchTickLock(dbPath string) (held bool, unlock func(), err error) {
	unlock = func() {}
	lockPath := dbPath + ".dispatch.lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return true, unlock, nil // degrade
	}
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return true, unlock, nil
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return false, unlock, nil
	}
	unlock = func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}
	return true, unlock, nil
}

func dispatchOnceLocked(db *sql.DB, opts DispatchOnceOpts) (DispatchResult, error) {
	res := DispatchResult{
		ReconciledOrphans:       []string{},
		ReapedTerminalWorkers:   []string{},
		Spawned:                 []SpawnedRow{},
		SkippedUnassigned:       []string{},
		AutoAssignedDefault:     []string{},
		SkippedNonspawnable:     []string{},
		Crashed:                 []string{},
		AutoBlocked:             []string{},
		TimedOut:                []string{},
		Stale:                   []string{},
		RateLimited:             []string{},
		SkippedPerProfileCapped: []PerProfileCap{},
		RespawnGuarded:          []RespawnGuard{},
	}
	if err := runReclaimPhase(db, &res, opts); err != nil {
		return res, err
	}
	maySpawn, budget, err := tickSpawnBudget(db, &res, opts)
	if err != nil {
		return res, err
	}
	if !maySpawn {
		return res, nil
	}
	ready, err := laneRows(db, "ready")
	if err != nil {
		return res, err
	}
	var review []laneRow
	if !opts.DisableReviewDispatch {
		review, err = laneRows(db, "review")
		if err != nil {
			return res, err
		}
	}
	perProfileCap := opts.MaxInProgressPerProfile
	perProfileRunning := map[string]int{}
	if perProfileCap != nil && *perProfileCap > 0 {
		rows, err := db.Query(`SELECT assignee, COUNT(*) AS n FROM tasks
			WHERE status = 'running' AND assignee IS NOT NULL GROUP BY assignee`)
		if err != nil {
			return res, err
		}
		for rows.Next() {
			var who string
			var n int
			if rows.Scan(&who, &n) == nil {
				perProfileRunning[who] = n
			}
		}
		rows.Close()
	} else {
		perProfileCap = nil
	}
	readyBudget := budget
	if budget != nil && *budget > 0 && anySpawnableReview(review, perProfileCap, perProfileRunning) {
		b := *budget - 1
		if b < 0 {
			b = 0
		}
		readyBudget = &b
	}
	defaultAssignee := ""
	if opts.DefaultAssignee != nil {
		defaultAssignee = strings.TrimSpace(*opts.DefaultAssignee)
	}
	spawned := 0
	for _, row := range ready {
		if readyBudget != nil && spawned >= *readyBudget {
			break
		}
		assignee := ""
		if row.Assignee != nil {
			assignee = *row.Assignee
		}
		if assignee == "" {
			assignee = fillDefaultAssignee(db, row.ID, defaultAssignee, &res, opts.DryRun)
			if assignee == "" {
				continue
			}
		}
		if dispatchLaneTask(db, row, assignee, &res, "ready", opts, perProfileCap, perProfileRunning) {
			spawned++
		}
	}
	for _, row := range review {
		if budget != nil && spawned >= *budget {
			break
		}
		if row.Assignee == nil || *row.Assignee == "" {
			res.SkippedUnassigned = append(res.SkippedUnassigned, row.ID)
			continue
		}
		if dispatchLaneTask(db, row, *row.Assignee, &res, "review", opts, perProfileCap, perProfileRunning) {
			spawned++
		}
	}
	return res, nil
}

type laneRow struct {
	ID       string
	Assignee *string
}

func laneRows(db *sql.DB, status string) ([]laneRow, error) {
	// status is controlled (ready/review only)
	q := `SELECT id, assignee FROM tasks WHERE status = ? AND claim_lock IS NULL ORDER BY priority DESC, created_at ASC`
	rows, err := db.Query(q, status)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []laneRow
	for rows.Next() {
		var r laneRow
		var a sql.NullString
		if err := rows.Scan(&r.ID, &a); err != nil {
			return nil, err
		}
		r.Assignee = scanNullString(a)
		out = append(out, r)
	}
	return out, rows.Err()
}

func anySpawnableReview(rows []laneRow, cap *int, running map[string]int) bool {
	for _, r := range rows {
		if r.Assignee == nil || *r.Assignee == "" {
			continue
		}
		if !profileExistsHere(*r.Assignee) {
			continue
		}
		if cap != nil && running[*r.Assignee] >= *cap {
			continue
		}
		return true
	}
	return false
}

func runReclaimPhase(db *sql.DB, res *DispatchResult, opts DispatchOnceOpts) error {
	// dispatch-a: zombie/reap/crash/stale/runtime sweeps are no-ops without
	// live workers; release_stale_claims + recompute_ready are real.
	n, err := releaseStaleClaims(db, opts.FailureLimit)
	if err != nil {
		return err
	}
	res.Reclaimed = n
	promoted, err := RecomputeReady(db, opts.FailureLimit)
	if err != nil {
		return err
	}
	res.Promoted = promoted
	return nil
}

func releaseStaleClaims(db *sql.DB, failureLimit int) (int, error) {
	now := nowUnix()
	rows, err := db.Query(`SELECT id FROM tasks WHERE status = 'running' AND claim_expires IS NOT NULL AND claim_expires < ?`, now)
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	reclaimed := 0
	for _, id := range ids {
		ok, err := ReclaimTask(db, id, strPtr("stale_claim_expired"))
		if err != nil {
			return reclaimed, err
		}
		if ok {
			reclaimed++
		}
	}
	return reclaimed, nil
}

func tickSpawnBudget(db *sql.DB, res *DispatchResult, opts DispatchOnceOpts) (bool, *int, error) {
	var running int
	if opts.MaxSpawn != nil || opts.MaxInProgress != nil {
		if err := db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE status = 'running'`).Scan(&running); err != nil {
			return false, nil, err
		}
	}
	var spawnBudget *int
	if opts.MaxSpawn != nil {
		if running >= *opts.MaxSpawn {
			return false, nil, nil
		}
		b := *opts.MaxSpawn - running
		spawnBudget = &b
	}
	if opts.MaxInProgress != nil {
		// Host-level: other boards omitted in dispatch-a (single-board CLI).
		if running >= *opts.MaxInProgress {
			return false, nil, nil
		}
		remaining := *opts.MaxInProgress - running
		if spawnBudget == nil || *spawnBudget > remaining {
			spawnBudget = &remaining
		}
	}
	pressure := MemoryPressureLevel()
	if pressure == "critical" {
		res.MemoryPressure = &pressure
		return false, nil, nil
	}
	if pressure == "elevated" {
		res.MemoryPressure = &pressure
		one := 1
		if spawnBudget == nil || *spawnBudget > 1 {
			spawnBudget = &one
		}
	}
	return true, spawnBudget, nil
}

func fillDefaultAssignee(db *sql.DB, taskID, defaultAssignee string, res *DispatchResult, dryRun bool) string {
	if defaultAssignee == "" {
		res.SkippedUnassigned = append(res.SkippedUnassigned, taskID)
		return ""
	}
	if dryRun {
		res.AutoAssignedDefault = append(res.AutoAssignedDefault, taskID)
		return defaultAssignee
	}
	tx, err := db.Begin()
	if err != nil {
		res.SkippedUnassigned = append(res.SkippedUnassigned, taskID)
		return ""
	}
	defer tx.Rollback()
	r, err := tx.Exec(`UPDATE tasks SET assignee = ? WHERE id = ? AND (assignee IS NULL OR assignee = '')`, defaultAssignee, taskID)
	if err != nil {
		res.SkippedUnassigned = append(res.SkippedUnassigned, taskID)
		return ""
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		var cur sql.NullString
		_ = tx.QueryRow(`SELECT assignee FROM tasks WHERE id = ?`, taskID).Scan(&cur)
		if !cur.Valid || cur.String == "" {
			res.SkippedUnassigned = append(res.SkippedUnassigned, taskID)
		}
		return ""
	}
	_ = AppendEvent(tx, taskID, "assigned", map[string]any{
		"assignee": defaultAssignee, "source": "kanban.default_assignee",
	}, nil)
	if err := tx.Commit(); err != nil {
		res.SkippedUnassigned = append(res.SkippedUnassigned, taskID)
		return ""
	}
	res.AutoAssignedDefault = append(res.AutoAssignedDefault, taskID)
	return defaultAssignee
}

func dispatchLaneTask(db *sql.DB, row laneRow, assignee string, res *DispatchResult, lane string, opts DispatchOnceOpts, perProfileCap *int, perProfileRunning map[string]int) bool {
	taskID := row.ID
	if !profileExistsHere(assignee) {
		res.SkippedNonspawnable = append(res.SkippedNonspawnable, taskID)
		if !opts.DryRun {
			_ = appendSkippedNonspawnable(db, taskID, assignee)
		}
		return false
	}
	if perProfileCap != nil {
		cur := perProfileRunning[assignee]
		if cur >= *perProfileCap {
			res.SkippedPerProfileCapped = append(res.SkippedPerProfileCapped, PerProfileCap{taskID, assignee, cur})
			return false
		}
	}
	reason, err := CheckRespawnGuard(db, taskID, lane)
	if err == nil && reason != "" {
		res.RespawnGuarded = append(res.RespawnGuarded, RespawnGuard{taskID, reason})
		if !opts.DryRun {
			_ = AppendEvent(db, taskID, "respawn_guarded", map[string]any{"reason": reason}, nil)
		}
		return false
	}
	if opts.DryRun {
		res.Spawned = append(res.Spawned, SpawnedRow{taskID, assignee, ""})
		if perProfileCap != nil {
			perProfileRunning[assignee] = perProfileRunning[assignee] + 1
		}
		return true
	}
	return tryDispatchSpawn(db, taskID, assignee, lane, res, opts, perProfileCap, perProfileRunning)
}

func appendSkippedNonspawnable(db *sql.DB, taskID, assignee string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind sql.NullString
	var payload sql.NullString
	_ = tx.QueryRow(`SELECT kind, payload FROM task_events WHERE task_id = ? ORDER BY created_at DESC, id DESC LIMIT 1`, taskID).Scan(&kind, &payload)
	want, _ := jsonMarshalNoHTML(map[string]any{"assignee": assignee})
	if kind.Valid && kind.String == "skipped_nonspawnable" && payload.Valid && payload.String == string(want) {
		return tx.Rollback()
	}
	if err := AppendEvent(tx, taskID, "skipped_nonspawnable", map[string]any{"assignee": assignee}, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func ProfileExistsForDispatch(name string) bool { return profileExistsHere(name) }

func profileExistsHere(name string) bool {
	canon := CanonicalAssignee(name)
	if canon == nil {
		return false
	}
	for _, p := range ListProfilesOnDisk() {
		if p == *canon || strings.EqualFold(p, name) {
			return true
		}
	}
	return false
}

func strPtr(s string) *string { return &s }

// PositiveInt is official _positive_int (minimum 1); nil default when invalid.
func PositiveInt(v any, def *int) *int {
	switch x := v.(type) {
	case nil:
		return def
	case int:
		if x >= 1 {
			return &x
		}
	case int64:
		i := int(x)
		if i >= 1 {
			return &i
		}
	case float64:
		i := int(x)
		if i >= 1 {
			return &i
		}
	}
	return def
}

const (
	memoryGuardMBPerWorker      = 512
	derivedMaxInProgressFloor   = 2
	derivedMaxInProgressCeiling = 8
)

// ResolveMaxInProgress: configured wins; else memory-derived (unknown → nil).
func ResolveMaxInProgress(configured *int) *int {
	if configured != nil {
		return configured
	}
	return deriveDefaultMaxInProgress()
}

func deriveDefaultMaxInProgress() *int {
	totalKib := memTotalKib()
	if totalKib <= 0 {
		return nil
	}
	workers := (totalKib / 1024) / memoryGuardMBPerWorker
	if workers < derivedMaxInProgressFloor {
		workers = derivedMaxInProgressFloor
	}
	if workers > derivedMaxInProgressCeiling {
		workers = derivedMaxInProgressCeiling
	}
	return &workers
}

func memTotalKib() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				var n int
				fmt.Sscanf(fields[1], "%d", &n)
				return n
			}
		}
	}
	return 0
}

func memAvailableKib() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				var n int
				fmt.Sscanf(fields[1], "%d", &n)
				return n
			}
		}
	}
	return 0
}

// MemoryPressureLevel is official _memory_pressure_level (ok/elevated/critical/unknown).
func MemoryPressureLevel() string {
	avail, total := memAvailableKib(), memTotalKib()
	if avail <= 0 || total <= 0 {
		return "unknown"
	}
	// Match gateway.memory_status.classify_pressure:
	// critical < 64 MiB or < 5%; elevated < 128 MiB or < 15%.
	pct := float64(avail) / float64(total)
	if avail < 64*1024 || pct < 0.05 {
		return "critical"
	}
	if avail < 128*1024 || pct < 0.15 {
		return "elevated"
	}
	return "ok"
}

// FormatDispatchText is official _cmd_dispatch human output.
func FormatDispatchText(res DispatchResult, dryRun bool, defaultAssignee *string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Reclaimed:    %d\n", res.Reclaimed)
	if len(res.ReapedTerminalWorkers) > 0 {
		fmt.Fprintf(&b, "Reaped workers of finished tasks: %s\n", strings.Join(res.ReapedTerminalWorkers, ", "))
	}
	for _, pair := range []struct {
		label string
		items []string
	}{
		{"Crashed:     ", res.Crashed},
		{"Timed out:   ", res.TimedOut},
		{"Stale:       ", res.Stale},
		{"Auto-blocked:", res.AutoBlocked},
	} {
		fmt.Fprintf(&b, "%s %d\n", pair.label, len(pair.items))
		if len(pair.items) > 0 {
			fmt.Fprintf(&b, "  %s\n", strings.Join(pair.items, ", "))
		}
	}
	fmt.Fprintf(&b, "Promoted:     %d\n", res.Promoted)
	fmt.Fprintf(&b, "Spawned:      %d\n", len(res.Spawned))
	tag := ""
	if dryRun {
		tag = " (dry)"
	}
	for _, s := range res.Spawned {
		ws := s.Workspace
		if ws == "" {
			ws = "-"
		}
		fmt.Fprintf(&b, "  - %s  ->  %s  @ %s%s\n", s.TaskID, s.Assignee, ws, tag)
	}
	if len(res.AutoAssignedDefault) > 0 {
		fmt.Fprintf(&b, "Auto-assigned to kanban.default_assignee=%s: %s\n",
			pyRepr(strOr(defaultAssignee, "")), strings.Join(res.AutoAssignedDefault, ", "))
	}
	if len(res.SkippedUnassigned) > 0 {
		fmt.Fprintf(&b, "Skipped (unassigned): %s\n", strings.Join(res.SkippedUnassigned, ", "))
	}
	for _, c := range res.SkippedPerProfileCapped {
		fmt.Fprintf(&b, "Deferred (%s at per-profile cap, %d running): %s\n", c.Assignee, c.Current, c.TaskID)
	}
	if len(res.SkippedNonspawnable) > 0 {
		fmt.Fprintf(&b, "Skipped (non-spawnable assignee — terminal lane, OK): %s\n", strings.Join(res.SkippedNonspawnable, ", "))
	}
	for _, g := range res.RespawnGuarded {
		fmt.Fprintf(&b, "Guarded (%s): %s\n", g.Reason, g.TaskID)
	}
	if len(res.RateLimited) > 0 {
		fmt.Fprintf(&b, "Rate-limited (released to ready, no failure counted): %s\n", strings.Join(res.RateLimited, ", "))
	}
	if res.SkippedLocked {
		fmt.Fprintln(&b, "Skipped: another dispatcher holds this board's lock (no writes this tick)")
	}
	if res.MemoryPressure != nil {
		fmt.Fprintf(&b, "Memory pressure %s: new workers restricted this tick\n", *res.MemoryPressure)
	}
	return b.String()
}

// dispatchJSON is official _cmd_dispatch --json object (field order matters).
type dispatchJSON struct {
	Reclaimed               int              `json:"reclaimed"`
	Crashed                 []string         `json:"crashed"`
	TimedOut                []string         `json:"timed_out"`
	Stale                   []string         `json:"stale"`
	AutoBlocked             []string         `json:"auto_blocked"`
	Promoted                int              `json:"promoted"`
	ReapedTerminalWorkers   []string         `json:"reaped_terminal_workers"`
	Spawned                 []spawnedJSON    `json:"spawned"`
	SkippedUnassigned       []string         `json:"skipped_unassigned"`
	SkippedNonspawnable     []string         `json:"skipped_nonspawnable"`
	SkippedPerProfileCapped []perProfileJSON `json:"skipped_per_profile_capped"`
	AutoAssignedDefault     []string         `json:"auto_assigned_default"`
	RespawnGuarded          []guardJSON      `json:"respawn_guarded"`
	RateLimited             []string         `json:"rate_limited"`
	SkippedLocked           bool             `json:"skipped_locked"`
	MemoryPressure          *string          `json:"memory_pressure"`
}

type spawnedJSON struct {
	TaskID    string `json:"task_id"`
	Assignee  string `json:"assignee"`
	Workspace string `json:"workspace"`
}

type perProfileJSON struct {
	TaskID   string `json:"task_id"`
	Assignee string `json:"assignee"`
	Current  int    `json:"current"`
}

type guardJSON struct {
	TaskID string `json:"task_id"`
	Reason string `json:"reason"`
}

// FormatDispatchJSON is official _cmd_dispatch --json payload (indent=2).
func FormatDispatchJSON(res DispatchResult) string {
	spawned := make([]spawnedJSON, 0, len(res.Spawned))
	for _, s := range res.Spawned {
		spawned = append(spawned, spawnedJSON{s.TaskID, s.Assignee, s.Workspace})
	}
	capped := make([]perProfileJSON, 0, len(res.SkippedPerProfileCapped))
	for _, c := range res.SkippedPerProfileCapped {
		capped = append(capped, perProfileJSON{c.TaskID, c.Assignee, c.Current})
	}
	guarded := make([]guardJSON, 0, len(res.RespawnGuarded))
	for _, g := range res.RespawnGuarded {
		guarded = append(guarded, guardJSON{g.TaskID, g.Reason})
	}
	payload := dispatchJSON{
		Reclaimed:               res.Reclaimed,
		Crashed:                 res.Crashed,
		TimedOut:                res.TimedOut,
		Stale:                   res.Stale,
		AutoBlocked:             res.AutoBlocked,
		Promoted:                res.Promoted,
		ReapedTerminalWorkers:   res.ReapedTerminalWorkers,
		Spawned:                 spawned,
		SkippedUnassigned:       res.SkippedUnassigned,
		SkippedNonspawnable:     res.SkippedNonspawnable,
		SkippedPerProfileCapped: capped,
		AutoAssignedDefault:     res.AutoAssignedDefault,
		RespawnGuarded:          guarded,
		RateLimited:             res.RateLimited,
		SkippedLocked:           res.SkippedLocked,
		MemoryPressure:          res.MemoryPressure,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "{}\n"
	}
	return string(b) + "\n"
}
