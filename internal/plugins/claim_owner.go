package plugins

import (
	"encoding/json"
	"time"
)

// ClaimOwner is official idle-claim owner record shape
// ({pid, start, machine, image}) — fixture only, never written to a lock.
type ClaimOwner struct {
	PID     int
	Start   int    // process start (unix); 0 + !HasStart → missing
	HasStart bool
	Machine string // empty → missing / None
	Image   string
	HasImage bool // distinguish missing image key vs empty
}

// ClaimOwnerContext is the injected environment for OwnerAliveReadonly
// (no real /proc or pid probes).
type ClaimOwnerContext struct {
	CurrentPID     int
	CurrentImage   string
	CurrentMachine string
	LiveStart      *int // nil → get_process_start_time returned None
	PidExists      bool
}

// ParseClaimOwnerJSON is official _read_owner over fixture text (no lock I/O).
// Returns ok=false for unreadable / non-object (same as None).
func ParseClaimOwnerJSON(text string) (owner *ClaimOwner, ok bool) {
	var raw any
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return nil, false
	}
	m, isMap := raw.(map[string]any)
	if !isMap {
		return nil, false
	}
	return claimOwnerFromMap(m), true
}

func claimOwnerFromMap(m map[string]any) *ClaimOwner {
	o := &ClaimOwner{}
	switch v := m["pid"].(type) {
	case float64:
		o.PID = int(v)
	case int:
		o.PID = v
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			o.PID = int(n)
		}
	}
	switch v := m["start"].(type) {
	case float64:
		o.Start = int(v)
		o.HasStart = true
	case int:
		o.Start = v
		o.HasStart = true
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			o.Start = int(n)
			o.HasStart = true
		}
	}
	if s, ok := m["machine"].(string); ok {
		o.Machine = s
	}
	if _, exists := m["image"]; exists {
		o.HasImage = true
		if s, ok := m["image"].(string); ok {
			o.Image = s
		}
	}
	return o
}

// ClaimOwnerMap is the JSON-shaped map official _owner_record would serialize.
func ClaimOwnerMap(pid, start int, machine, image string) map[string]any {
	var mach any
	if machine != "" {
		mach = machine
	}
	return map[string]any{
		"pid":     pid,
		"start":   start,
		"machine": mach,
		"image":   image,
	}
}

// OwnerAliveReadonly is official _owner_alive with injected context.
// Returns nil when liveness cannot be proven either way.
func OwnerAliveReadonly(owner *ClaimOwner, ctx ClaimOwnerContext) *bool {
	if owner == nil {
		return nil
	}
	pid, start, machine := owner.PID, owner.Start, owner.Machine
	if !owner.HasStart {
		return nil
	}
	// type(pid) is not int or pid <= 0 or type(start) is not int or not machine or machine != _machine()
	if pid <= 0 || machine == "" || machine != ctx.CurrentMachine {
		return nil
	}
	// pid == current and image not in (None, current image) → False (pre-exec leftover)
	if pid == ctx.CurrentPID {
		if owner.HasImage && owner.Image != "" && owner.Image != ctx.CurrentImage {
			f := false
			return &f
		}
		// image missing or matches → continue to live checks
	}
	if ctx.LiveStart != nil && *ctx.LiveStart != start {
		f := false
		return &f
	}
	if !ctx.PidExists {
		f := false
		return &f
	}
	if ctx.LiveStart != nil {
		t := true
		return &t
	}
	return nil
}

// ClaimAbandonedReadonly is official _abandoned over fixture owner + mtime
// (no lock file). alive from OwnerAliveReadonly; unknown → age vs stale.
func ClaimAbandonedReadonly(owner *ClaimOwner, ctx ClaimOwnerContext, now, mtime time.Time, staleSeconds float64) bool {
	alive := OwnerAliveReadonly(owner, ctx)
	if alive != nil {
		return !*alive
	}
	return now.Sub(mtime).Seconds() > staleSeconds
}

// ReleaseWouldUnlink is official release_run unlink decision (no unlink).
// Unlinks when owner is None, or pid matches and image in (None, current image).
func ReleaseWouldUnlink(owner *ClaimOwner, currentPID int, currentImage string) bool {
	if owner == nil {
		return true
	}
	if owner.PID != currentPID {
		return false
	}
	if !owner.HasImage || owner.Image == "" || owner.Image == currentImage {
		return true
	}
	return false
}

// ClaimDirCreateFailedMeansRunAnyway documents claim_run: mkdir failure → True (run anyway).
func ClaimDirCreateFailedMeansRunAnyway() bool {
	return true
}
