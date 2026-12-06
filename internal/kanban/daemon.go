package kanban

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

// DaemonOpts are run_daemon / _cmd_daemon --force options.
type DaemonOpts struct {
	Interval     float64
	MaxSpawn     *int
	FailureLimit int
	Verbose      bool
	Out          io.Writer // verbose tick lines (stdout)
	Err          io.Writer // start banner + health warnings
}

// RunDaemon is official run_daemon + _cmd_daemon on_tick health/verbose.
// Bounded by HERMES_KANBAN_MAX_POLL_TICKS when set (oracle harness).
func RunDaemon(opts DaemonOpts) int {
	if opts.Interval <= 0 {
		opts.Interval = 60
	}
	if opts.FailureLimit <= 0 {
		opts.FailureLimit = DefaultFailureLimit
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.Err == nil {
		opts.Err = os.Stderr
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	healthBad := 0
	lastWarnAt := int64(0)
	const healthWindow = 6
	ticks := 0
	maxTicks := MaxPollTicks()

	for {
		select {
		case <-sigCh:
			fmt.Fprintln(opts.Out, "(dispatcher stopped)")
			return 0
		default:
		}

		res := daemonTick(opts)
		daemonOnTick(opts, res, &healthBad, &lastWarnAt, healthWindow)

		ticks++
		if maxTicks > 0 && ticks >= maxTicks {
			fmt.Fprintln(opts.Out, "(dispatcher stopped)")
			return 0
		}

		timer := time.NewTimer(time.Duration(opts.Interval * float64(time.Second)))
		select {
		case <-sigCh:
			timer.Stop()
			fmt.Fprintln(opts.Out, "(dispatcher stopped)")
			return 0
		case <-timer.C:
		}
	}
}

func daemonTick(opts DaemonOpts) DispatchResult {
	db, _, err := OpenRW("")
	if err != nil {
		fmt.Fprintf(opts.Err, "kanban daemon: %v\n", err)
		return DispatchResult{}
	}
	defer db.Close()

	maxInProgress := ResolveMaxInProgress(configuredMaxInProgress())
	defaultAssignee := configuredDefaultAssignee()
	if defaultAssignee != nil && !profileExistsHere(*defaultAssignee) {
		defaultAssignee = nil
	}
	res, err := DispatchOnce(db, DispatchOnceOpts{
		MaxSpawn:         opts.MaxSpawn,
		MaxInProgress:    maxInProgress,
		FailureLimit:     opts.FailureLimit,
		DefaultAssignee:  defaultAssignee,
		ReconcileOrphans: true,
	})
	if err != nil {
		fmt.Fprintf(opts.Err, "kanban daemon tick: %v\n", err)
		return DispatchResult{}
	}
	return res
}

func configuredMaxInProgress() *int {
	// Read via Open path's config — CLI also sets this; daemon re-resolves each tick.
	// PositiveInt on kanban.max_in_progress from LoadUser/Load happens in CLI for
	// dispatch; mirror here with a light config read.
	return configuredKanbanPositiveInt("max_in_progress")
}

func daemonOnTick(opts DaemonOpts, res DispatchResult, bad *int, lastWarn *int64, window int) {
	readyPending := len(res.SkippedUnassigned) > 0 || hasSpawnableReadyQuick()
	if readyPending && len(res.Spawned) == 0 {
		*bad++
	} else {
		*bad = 0
	}
	if *bad >= window {
		now := nowUnix()
		if now-*lastWarn >= 300 {
			held := describeSuppression(res)
			extra := ""
			if held != "" {
				extra = " Last tick held back: " + held + "."
			}
			fmt.Fprintf(opts.Err,
				"[%s] WARN dispatcher stuck: ready queue non-empty for %d consecutive ticks but 0 workers spawned successfully.%s Check profile health (venv, PATH, credentials) and `hermes kanban list --status ready` / `hermes kanban list --status blocked` for recent spawn_failed tasks.\n",
				fmtDaemonTS(now), *bad, extra)
			*lastWarn = now
		}
	}
	if !opts.Verbose {
		return
	}
	did := res.Reclaimed > 0 || len(res.Crashed) > 0 || len(res.TimedOut) > 0 ||
		res.Promoted > 0 || len(res.Spawned) > 0 || len(res.AutoBlocked) > 0 || len(res.Stale) > 0
	if !did {
		return
	}
	fmt.Fprintf(opts.Out,
		"[%s] reclaimed=%d crashed=%d timed_out=%d stale=%d promoted=%d spawned=%d auto_blocked=%d\n",
		fmtDaemonTS(nowUnix()), res.Reclaimed, len(res.Crashed), len(res.TimedOut),
		len(res.Stale), res.Promoted, len(res.Spawned), len(res.AutoBlocked))
}

func fmtDaemonTS(ts int64) string {
	// Official _fmt_ts: time.strftime("%Y-%m-%d %H:%M", time.localtime(ts))
	return time.Unix(ts, 0).In(time.Local).Format("2006-01-02 15:04")
}

func hasSpawnableReadyQuick() bool {
	db, _, err := OpenRW("")
	if err != nil {
		return false
	}
	defer db.Close()
	return HasSpawnableReady(db)
}

// HasSpawnableReady is official has_spawnable_ready.
func HasSpawnableReady(db *sql.DB) bool {
	rows, err := db.Query(`SELECT DISTINCT assignee FROM tasks
		WHERE status = 'ready' AND assignee IS NOT NULL AND claim_lock IS NULL`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var a sql.NullString
		if rows.Scan(&a) != nil || !a.Valid || a.String == "" {
			continue
		}
		if profileExistsHere(a.String) {
			return true
		}
	}
	return false
}

func describeSuppression(res DispatchResult) string {
	parts := []string{}
	if len(res.SkippedNonspawnable) > 0 {
		parts = append(parts, fmt.Sprintf("nonspawnable=%d", len(res.SkippedNonspawnable)))
	}
	if len(res.SkippedUnassigned) > 0 {
		parts = append(parts, fmt.Sprintf("unassigned=%d", len(res.SkippedUnassigned)))
	}
	if len(res.SkippedPerProfileCapped) > 0 {
		parts = append(parts, fmt.Sprintf("per_profile_capped=%d", len(res.SkippedPerProfileCapped)))
	}
	if len(res.RespawnGuarded) > 0 {
		parts = append(parts, fmt.Sprintf("respawn_guarded=%d", len(res.RespawnGuarded)))
	}
	if res.SkippedLocked {
		parts = append(parts, "locked")
	}
	if res.MemoryPressure != nil {
		parts = append(parts, "memory="+*res.MemoryPressure)
	}
	return joinComma(parts)
}

func joinComma(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	out := parts[0]
	for i := 1; i < len(parts); i++ {
		out += ", " + parts[i]
	}
	return out
}

// WritePidfile writes the daemon PID; best-effort.
func WritePidfile(path string) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(fmt.Sprintf("%d", os.Getpid())), 0o644)
}
