package curator

import (
	"path/filepath"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// isLockedSkill is tools.skill_lock.is_locked_skill with an explicit locked set.
func isLockedSkill(name string, locked set) bool {
	if len(locked) == 0 {
		return false
	}
	if locked[name] || locked[filepath.Base(name)] {
		return true
	}
	if d := FindSkill(name); d != "" {
		return locked[filepath.Base(d)]
	}
	return false
}

func archiveAsCurator(name string) bool {
	prev := LedgerActor
	LedgerActor = "curator"
	defer func() { LedgerActor = prev }()
	ok, _ := ArchiveSkill(name)
	return ok
}

// AutoCounts is the counter dict of apply_automatic_transitions (official key order).
func newAutoCounts() *pyval.Map {
	return m("marked_stale", int64(0), "archived", int64(0), "reactivated", int64(0), "checked", int64(0), "seeded", int64(0))
}

func incr(c *pyval.Map, k string) { c.Set(k, intOrZero(mget(c, k))+1) }

// ApplyAutomaticTransitions is agent.curator.apply_automatic_transitions.
func ApplyAutomaticTransitions(now time.Time) *pyval.Map {
	staleCutoff := now.Add(-time.Duration(StaleAfterDays()) * 24 * time.Hour)
	archiveCutoff := now.Add(-time.Duration(ArchiveAfterDays()) * 24 * time.Hour)
	protected := cronReferencedSkills()
	counts := newAutoCounts()
	lockedList, _ := LockedSkillNames(false)
	locked := set{}
	for _, n := range lockedList {
		locked[n] = true
	}
	setTo := func(name, state, key string) {
		SetState(name, state)
		incr(counts, key)
	}
	for _, row := range CuratedReport() {
		incr(counts, "checked")
		name := strOr(mget(row, "name"), "")
		if truthy(mget(row, "pinned")) || protected[name] || (len(locked) > 0 && isLockedSkill(name, locked)) {
			continue
		}
		persisted := true
		if mhas(row, "_persisted") {
			persisted = truthy(mget(row, "_persisted"))
		}
		if !persisted {
			SeedRecordIfMissing(name)
			incr(counts, "seeded")
			continue
		}
		_, hasAct := parseISO(orNil(mget(row, "last_activity_at")))
		if mget(row, "provenance") == "bundled" && intOrZero(mget(row, "use_count")) == 0 && !hasAct && !truthy(mget(row, "first_seen_at")) {
			ReanchorClock(name)
			incr(counts, "seeded")
			continue
		}
		anchor, ok := parseISO(orNil(mget(row, "last_activity_at")))
		if !ok {
			if anchor, ok = parseISO(orNil(mget(row, "created_at"))); !ok {
				anchor = now
			}
		}
		current := any(StateActive)
		if mhas(row, "state") {
			current = mget(row, "state")
		}
		if intOrZero(mget(row, "use_count")) == 0 && anchor.After(staleCutoff) {
			if current == StateStale {
				setTo(name, StateActive, "reactivated")
			}
			continue
		}
		switch {
		case !anchor.After(archiveCutoff) && current != StateArchived:
			if archiveAsCurator(name) {
				incr(counts, "archived")
			}
		case !anchor.After(staleCutoff) && current == StateActive:
			setTo(name, StateStale, "marked_stale")
		case anchor.After(staleCutoff) && current == StateStale:
			setTo(name, StateActive, "reactivated")
		}
	}
	return counts
}
