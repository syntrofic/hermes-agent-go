package cron

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHeadlessHoldsAgentWithoutGateway(t *testing.T) {
	s := testStore(t)
	j, err := s.Create(CreateOpts{Prompt: "agent task", Schedule: "every 5m", Now: s.now().Add(-6 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	if err := s.HeadlessTick(context.Background(), nil, r); err != nil {
		t.Fatal(err)
	}
	rows, err := s.LoadJobsRaw()
	if err != nil {
		t.Fatal(err)
	}
	hint, _ := rows[0]["last_fire_error"].(map[string]any)
	if r.calls != 0 || hint["detail"] != "Skipped: "+GatewayDownHint || rows[0]["next_run_at"] != j.NextRunAt {
		t.Fatalf("refusal changed slot or attempted a run: %+v", rows[0])
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), "executions.db")); !os.IsNotExist(err) {
		t.Fatalf("unexpected ledger: %v", err)
	}
	probe := func() string { return "" }
	if err := s.HeadlessTick(context.Background(), probe, r); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(j.ID)
	if err != nil || r.calls != 1 || got.NextRunAt == j.NextRunAt || got.Extra["last_fire_error"] != nil {
		t.Fatalf("retry %+v, %v", got, err)
	}
}

func TestHeadlessCatchUp(t *testing.T) {
	for _, tc := range []struct {
		name     string
		schedule string
		override any
		global   bool
		calls    int
		missed   string
	}{
		{"coalesce", "every 5m", nil, true, 1, "missed ×3"},
		{"skip", "every 5m", nil, false, 0, "missed ×4"},
		{"jobWins", "every 5m", true, false, 1, "missed ×3"},
		{"expired", "in 5m", nil, true, 0, "missed ×1"},
		{"optedIn", "in 5m", true, false, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testStore(t)
			if !tc.global {
				if err := os.WriteFile(filepath.Join(s.Home, "config.yaml"), []byte("cron:\n  catch_up_missed: false\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			j, err := s.Create(CreateOpts{Prompt: "job", Schedule: tc.schedule, Now: s.now().Add(-20 * time.Minute)})
			if err != nil {
				t.Fatal(err)
			}
			if tc.override != nil {
				if err := s.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
					jobs[0]["catch_up"] = tc.override
					return jobs, nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			r := &fakeRunner{}
			for i := 0; i < 2; i++ {
				if err := s.HeadlessTick(context.Background(), func() string { return "" }, r); err != nil {
					t.Fatal(err)
				}
			}
			rows, err := s.ListExecutions(&j.ID, 10)
			if err != nil {
				t.Fatal(err)
			}
			missed := ""
			for _, row := range rows {
				if row["status"] == "missed" {
					missed = asString(row["error"])
				}
			}
			want := tc.calls
			if tc.missed != "" {
				want++
			}
			if r.calls != tc.calls || len(rows) != want || !strings.HasPrefix(missed, tc.missed) {
				t.Fatalf("calls=%d, rows=%+v", r.calls, rows)
			}
		})
	}
}

func TestHeadlessEstopAndExclusion(t *testing.T) {
	s := testStore(t)
	j, err := s.Create(CreateOpts{Prompt: "agent task", Schedule: "every 5m", Now: s.now().Add(-6 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stop := filepath.Join(s.Home, "ESTOP")
	if err := os.WriteFile(stop, nil, 0600); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	probe := func() string { return "" }
	if err := s.HeadlessTick(ctx, probe, r); err != nil || r.calls != 0 {
		t.Fatalf("ESTOP run: calls=%d, err=%v", r.calls, err)
	}
	if err := os.Remove(stop); err != nil {
		t.Fatal(err)
	}
	block := blockingCronRunner{started: make(chan struct{})}
	done := make(chan error, 1)
	go func() { done <- s.HeadlessTick(ctx, probe, block) }()
	select {
	case err := <-done:
		t.Fatalf("early exit: %v", err)
	case <-ctx.Done():
		t.Fatal("runner never started")
	case <-block.started:
	}
	if _, err := s.Create(CreateOpts{Prompt: "second job", Schedule: "every 5m", Now: s.now().Add(-6 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if err := s.HeadlessTick(ctx, probe, r); err != nil || r.calls != 0 {
		t.Fatalf("duplicate tick: calls=%d, err=%v", r.calls, err)
	}
	if _, err := s.CancelRun(j.ID, "cancel for test"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestHeadlessRevalidatesAfterDiscovery(t *testing.T) {
	s := testStore(t)
	_, err := s.Create(CreateOpts{Prompt: "agent task", Schedule: "every 5m", Now: s.now().Add(-6 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{}
	probe := func() string {
		if err := s.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
			jobs[0]["next_run_at"] = formatISO(s.now().Add(30 * time.Minute))
			return jobs, nil
		}); err != nil {
			t.Fatal(err)
		}
		return ""
	}
	if err := s.HeadlessTick(context.Background(), probe, r); err != nil || r.calls != 0 {
		t.Fatalf("stale run: calls=%d, err=%v", r.calls, err)
	}
}
