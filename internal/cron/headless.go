package cron

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"gopkg.in/yaml.v3"
)

// GatewayDownHint is the headless scheduler's refusal. The command must never
// start a gateway in order to make a job runnable.
const GatewayDownHint = "the gateway is not running, so agent jobs cannot fire; they run at the next tick once it is up. Start it with `hermes gateway start` (or `hermes gateway install` for a service)."

type cronSettings struct {
	CatchUp       *bool `yaml:"catch_up_missed"`
	ScriptTimeout int   `yaml:"script_timeout_seconds"`
}

func readSettings(root string) cronSettings {
	var cfg struct {
		Cron cronSettings `yaml:"cron"`
	}
	if data, err := os.ReadFile(filepath.Join(root, "config.yaml")); err == nil {
		_ = yaml.Unmarshal(data, &cfg)
	}
	return cfg.Cron
}

// dispatch describes a snapshot, not a claim. Revalidate before advancing
// the slot or running the job: an edit could change a script into an agent.
type dispatch struct {
	admitted func()
	slot     string
	noAgent  bool
	schedule Schedule
	skip     bool
	next     string
	missed   int
	detail   string
}

func (d dispatch) matches(j Job, now time.Time) bool {
	if d.admitted != nil && j.Deliver != "" && j.Deliver != "local" {
		return false
	}
	return d.slot == JobNextRun(j) && d.noAgent == j.NoAgent && d.schedule == j.Schedule &&
		IsRunnable(j) && IsDue(j, now) && asString(j.PausedAt) == "" && !claimIsLive(j.FireClaim, now, FireClaimTTL) &&
		!claimIsLive(j.RunClaim, now, runClaimTTL())
}

func (s *Store) planDispatch(j Job, now time.Time, cfg cronSettings) dispatch {
	d := dispatch{slot: JobNextRun(j), schedule: j.Schedule, noAgent: j.NoAgent}
	loc := jobLocation(j, s.loc())
	first, err := parseISO(d.slot, loc)
	if err != nil || ExtraFireQueued(j) {
		return d
	}
	recurring := IsRecurring(j)
	catchUp := recurring && (cfg.CatchUp == nil || *cfg.CatchUp)
	grace := time.Duration(OneshotGraceSeconds) * time.Second
	if recurring {
		if value, err := normalizeGrace(j.GraceMinutes); err == nil && value != nil {
			grace = max(grace, time.Duration(value.(int))*time.Minute)
			catchUp = false
		} else {
			next, _ := NextRun(j.Schedule, first, loc)
			if t, err := parseISO(next, loc); err == nil {
				grace = max(grace, min(t.Sub(first)/2, 2*time.Hour))
			}
		}
	}
	if now.Sub(first) <= grace {
		return d
	}
	var override *bool
	if json.Unmarshal(j.Extra["catch_up"], &override) == nil && override != nil {
		catchUp = *override
	}
	if !recurring {
		if j.Schedule.Kind == "once" && !catchUp {
			d.skip = true
			d.missed = 1
			d.detail = "one-shot past its grace window; catch-up off"
		}
		return d
	}
	d.next, _ = NextRun(j.Schedule, now, loc)
	if d.next == "" {
		return d
	}
	const capSlots = 1000
	for cursor := first; !cursor.After(now) && d.missed < capSlots; {
		d.missed++
		slot, _ := NextRun(j.Schedule, cursor, loc)
		t, err := parseISO(slot, loc)
		if err != nil || !t.After(cursor) {
			break
		}
		cursor = t
	}
	capped := d.missed == capSlots
	if catchUp {
		d.missed--
		d.detail = "collapsed into one catch-up run"
	} else {
		d.skip = true
		d.detail = "skipped, catch-up off; next run " + d.next
	}
	if capped {
		d.detail += "; counting stopped at 1000"
	}
	return d
}

func (s *Store) recordMissed(db *sql.DB, id string, d dispatch) error {
	now := s.nowISO()
	_, err := db.Exec(`INSERT INTO executions
	    (id,job_id,source,process_id,pid,status,claimed_at,finished_at,error,scheduled_instant)
	    VALUES (?,?,'scheduler',?,?,'missed',?,?,?,?)`,
		uuid.NewString(), id, machineID(), os.Getpid(), now, now, fmt.Sprintf("missed ×%d (%s)", d.missed, d.detail), d.slot)
	return err
}

// Only book a missed slot after the updated schedule is durable. A failed
// jobs.json write must not book the same miss every minute.
func (s *Store) skipDispatch(id string, d dispatch, hint string) error {
	saved := false
	err := s.WithJobsLock(func() error {
		f, err := s.Load()
		if err != nil {
			return err
		}
		for i := range f.Jobs {
			j := &f.Jobs[i]
			if j.ID != id || !d.matches(*j, s.now()) {
				continue
			}
			switch {
			case hint != "":
				if j.Extra == nil {
					j.Extra = make(map[string]json.RawMessage)
				}
				j.Extra["last_fire_error"], _ = json.Marshal(map[string]string{"at": s.nowISO(), "detail": "Skipped: " + hint})
				delete(j.Extra, "pending_slot")
				j.RunClaim = nil
			case d.schedule.Kind == "once":
				if j.FireClaim != nil || j.RunClaim != nil {
					return nil
				}
				f.Jobs = append(f.Jobs[:i], f.Jobs[i+1:]...)
			default:
				j.NextRunAt = d.next
			}
			saved = true
			return s.Save(f)
		}
		return nil
	})
	if err != nil || !saved || hint != "" {
		return err
	}
	db, err := s.openLedgerDB("executions.db", 30000, true, initExecutions)
	if err != nil {
		return err
	}
	defer db.Close()
	return s.recordMissed(db, id, d)
}

// HeadlessTick is the external CLI scheduler. A concurrent tick is a no-op.
// gatewayHint returns "" only when agent work may run without bootstrapping
// a gateway. Script-only jobs never need discovery.
func (s *Store) HeadlessTick(ctx context.Context, gatewayHint func() string, runner Runner) error {
	for _, root := range []string{s.Home, home.RootForEnvHome(s.Home, home.DefaultRoot())} {
		if _, err := os.Stat(filepath.Join(root, "ESTOP")); err == nil {
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	if err := s.EnsureDirs(); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir(), ".tick.lock"), os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil
		}
		return err
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	rep, err := s.Tick(s.now())
	if err != nil || len(rep.Due) == 0 {
		return err
	}
	cfg := readSettings(s.Home)
	probed, hint := false, GatewayDownHint
	var errs []error
	for _, j := range rep.Due {
		if err := ctx.Err(); err != nil {
			return err
		}
		d := s.planDispatch(j, rep.Now, cfg)
		if d.skip {
			errs = append(errs, s.skipDispatch(j.ID, d, ""))
			continue
		}
		if !j.NoAgent {
			if !probed && gatewayHint != nil {
				probed = true
				hint = gatewayHint()
			}
			if hint != "" {
				errs = append(errs, s.skipDispatch(j.ID, d, hint))
				continue
			}
		}
		_, err := s.runLocal(ctx, j, "", runner, &d, false)
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
