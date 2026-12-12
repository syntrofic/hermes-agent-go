package cron

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRearmOneShotClockAndClaims(t *testing.T) {
	s := NewStore(t.TempDir())
	now := time.Date(2026, 6, 1, 14, 30, 1, 123456000, time.UTC)
	s.Now = func() time.Time { return now }
	t.Setenv("HERMES_CRON_TIMEOUT", "1200")
	host, _ := os.Hostname()
	for _, tc := range []struct {
		name, claim    string
		age            time.Duration
		owner, adopted string
		block          bool
	}{
		{"live fire", "fire_claim", 299 * time.Second, "other", "", true},
		{"expired fire", "fire_claim", FireClaimTTL, "other", "", false},
		{"live extended run", "run_claim", 59 * time.Minute, "other", "", true},
		{"expired run", "run_claim", time.Hour, "other", "", false},
		{"future claim", "run_claim", -time.Second, "other", "", false},
		{"dead local owner", "run_claim", time.Minute, host + ":2147483647", "", false},
		{"live adopted worker", "run_claim", time.Minute, host + ":2147483647", fmt.Sprintf("%s:%d:token", host, os.Getpid()), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := map[string]any{"id": "a", "name": "One", "schedule": map[string]any{"kind": "once"}, "state": "completed", "last_status": "ok", "repeat": map[string]any{"completed": 1, "times": 1, "extra": "retained"}, tc.claim: map[string]any{"at": formatPreciseISO(now.Add(-tc.age)), "by": tc.owner, "adopted_by": tc.adopted}}
			if err := s.SaveJobsRaw([]map[string]any{j}); err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(s.JobsPath())
			got, err := s.RearmOneshot("ONE", "")
			if tc.block {
				if err == nil || !strings.Contains(err.Error(), "over a live") {
					t.Fatalf("expected blocked claim, got %v", err)
				}
				after, _ := os.ReadFile(s.JobsPath())
				if string(after) != string(before) {
					t.Fatal("rejected operation changed jobs.json")
				}
				return
			}
			if err != nil || got == nil || JobNextRun(*got) != "2026-06-01T14:30:01.123456+00:00" || !IsDue(*got, now) {
				t.Fatalf("re-arm: %+v %v", got, err)
			}
			jobs, err := s.LoadJobsRaw()
			if err != nil {
				t.Fatal(err)
			}
			row := jobs[0]
			rep := row["repeat"].(map[string]any)
			if row["last_status"] != "ok" || rep["completed"] != float64(0) || rep["times"] != float64(1) || rep["extra"] != "retained" || row["fire_claim"] != nil || row["run_claim"] != nil {
				t.Fatalf("persisted record: %v", row)
			}
		})
	}
}
