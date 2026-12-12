package tuigateway

import (
	"database/sql"
	"fmt"
	"math"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	Register("rollback.list", rollbackList)
	Register("rollback.diff", rollbackDiff)
	Register("rollback.restore", rollbackRestore)
}

func rollbackManager(c Conn, p map[string]any) (*checkpoints.Manager, liveSession, *liveSession, error) {
	sid := strOrEmpty(p["session_id"])
	liveMu.Lock()
	ptr := liveByRuntime[sid]
	if ptr == nil || ptr.authoritative && c.Authority == nil {
		liveMu.Unlock()
		return nil, liveSession{}, nil, sql.ErrNoRows
	}
	s := *ptr
	liveMu.Unlock()
	if profile := strOrEmpty(p["profile"]); profile != "" {
		dir, ok := projectHome(profile)
		if !ok {
			return nil, s, ptr, fmt.Errorf("Profile '%s' does not exist.", profile)
		}
		if dir != s.ProfileHome {
			return nil, s, ptr, fmt.Errorf("profile does not match session")
		}
	}
	if s.CWD == "" {
		s.CWD, _ = os.Getwd()
	}
	if s.ProfileHome == "" {
		s.ProfileHome = hermesHomeDir()
	}
	return checkpoints.New(s.ProfileHome, s.CWD, truthy(s.options["checkpoints"])), s, ptr, nil
}

func rollbackList(c Conn, rid any, p map[string]any) any {
	m, _, _, err := rollbackManager(c, p)
	if err != nil {
		return Err(rid, 4001, "session not found")
	}
	rows := []any{}
	if m.Enabled {
		for _, row := range m.List() {
			rows = append(rows, map[string]any{"hash": row.Hash, "timestamp": row.Timestamp, "message": row.Reason})
		}
	}
	return OK(rid, map[string]any{"enabled": m.Enabled, "checkpoints": rows})
}

func rollbackDiff(c Conn, rid any, p map[string]any) any {
	m, _, _, err := rollbackManager(c, p)
	if err != nil {
		return Err(rid, 4001, "session not found")
	}
	target := strOrEmpty(p["hash"])
	if target == "" {
		return Err(rid, 4014, "hash required")
	}
	if !m.Enabled {
		return Err(rid, 5022, "Checkpoints are not enabled")
	}
	d, err := m.Diff(target)
	if err != nil {
		return Err(rid, 5022, err.Error())
	}
	raw := []rune(d.Text)
	if len(raw) > 4000 {
		raw = raw[:4000]
	}
	return OK(rid, map[string]any{"stat": d.Stat, "diff": string(raw), "baseline": d.Baseline})
}

func rollbackRestore(c Conn, rid any, p map[string]any) any {
	m, s, ptr, err := rollbackManager(c, p)
	if err != nil {
		return Err(rid, 4001, "session not found")
	}
	target := strOrEmpty(p["hash"])
	if target == "" {
		return Err(rid, 4014, "hash required")
	}
	if p["all"] != nil {
		if _, ok := p["all"].(bool); !ok {
			return ErrData(rid, 4001, "invalid_params", map[string]any{"reason": "invalid_params", "field": "all", "detail": "must be a boolean"})
		}
	}
	file := strOrEmpty(p["file_path"])
	if file == "" && s.Running {
		return Err(rid, 4009, "session busy")
	}
	if !m.Enabled {
		return OK(rid, map[string]any{"success": false, "error": "Checkpoints are not enabled"})
	}
	db, err := store.Open(store.DefaultPath(s.ProfileHome))
	if err != nil {
		return Err(rid, 5036, "Session storage is unavailable")
	}
	defer db.Close()
	var turn *store.ResumeTurn
	if file == "" {
		turn, err = db.BeginResumeTurn(s.SessionKey)
		if err != nil {
			return Err(rid, 4009, "session busy")
		}
		defer turn.Release()
	}
	all, _ := p["all"].(bool)
	taken, exact, _ := m.TakenAt(target)
	shouldRewind := file == "" && rollbackRewindsNewestTurn(s.History, taken, exact)
	result := m.Restore(target, file, file == "" && !all)
	if !result.Success {
		return OK(rid, result)
	}
	removed := 0
	if shouldRewind && turn != nil {
		if n, rewindErr := turn.Rewind(store.RewindTarget{Undo: 1}); rewindErr == nil {
			removed = n
			history, historyErr := displayHistory(db, s.SessionKey)
			if historyErr == nil {
				liveMu.Lock()
				if ptr != nil {
					ptr.History = history
				}
				liveMu.Unlock()
			}
		} else if !isNoTurnToRewind(rewindErr) {
			return OK(rid, map[string]any{
				"success": true, "restored_to": result.RestoredTo, "reason": result.Reason,
				"directory": result.Directory, "file": result.File, "restored_files": result.RestoredFiles,
				"skipped_user_edits": result.SkippedUserEdits, "skipped_oversize": result.SkippedOversize,
				"failed_deletes": result.FailedDeletes, "nested_repositories": result.NestedRepos,
				"history_removed": 0, "warning": "checkpoint restored, but session history rewind failed: " + rewindErr.Error(),
			})
		}
	}
	return OK(rid, map[string]any{
		"success": result.Success, "error": result.Error, "restored_to": result.RestoredTo,
		"reason": result.Reason, "directory": result.Directory, "file": result.File,
		"restored_files": result.RestoredFiles, "skipped_user_edits": result.SkippedUserEdits,
		"skipped_oversize": result.SkippedOversize, "failed_deletes": result.FailedDeletes,
		"nested_repositories": result.NestedRepos, "history_removed": removed,
	})
}

// rollbackRewindsNewestTurn mirrors the upstream checkpoint-time rule. A
// restore must not discard a kept turn that ended before the selected snapshot.
func rollbackRewindsNewestTurn(history []any, taken float64, exact bool) bool {
	lastUser := -1
	for i, raw := range history {
		row, _ := raw.(map[string]any)
		if row["role"] == "user" {
			lastUser = i
		}
	}
	if lastUser < 0 {
		return false
	}
	if taken <= 0 {
		return true
	}
	threshold := math.Floor(taken) + 1
	if exact {
		threshold = taken
	}
	seen, maxStamp := 0, 0.0
	for _, raw := range history[lastUser:] {
		row, _ := raw.(map[string]any)
		if row == nil {
			return true
		}
		stamp, _ := row["timestamp"].(float64)
		if stamp <= 0 {
			return true
		}
		seen++
		maxStamp = max(maxStamp, stamp)
	}
	if seen == 0 {
		return true
	}
	return maxStamp >= threshold
}

func isNoTurnToRewind(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no user turn")
}
