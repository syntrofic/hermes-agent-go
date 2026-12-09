package cron

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWithJobsLockReentrantSameGoroutine(t *testing.T) {
	s := testStore(t)
	var depths []int
	err := s.WithJobsLock(func() error {
		depths = append(depths, JobsLockDepth())
		return s.WithJobsLock(func() error {
			depths = append(depths, JobsLockDepth())
			// Nested Load/Save must not deadlock.
			f, err := s.Load()
			if err != nil {
				return err
			}
			f.Jobs = append(f.Jobs, Job{
				ID: "nested1", Name: "n", Prompt: "p", Enabled: true, State: "scheduled",
				CreatedAt: formatISO(time.Now().UTC()), Deliver: "local",
			})
			return s.Save(f)
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(depths) != 2 || depths[0] != 1 || depths[1] != 2 {
		t.Fatalf("depths=%v", depths)
	}
	if JobsLockDepth() != 0 {
		t.Fatalf("depth leaked: %d", JobsLockDepth())
	}
	f, err := s.Load()
	if err != nil || len(f.Jobs) != 1 || f.Jobs[0].ID != "nested1" {
		t.Fatalf("file=%+v err=%v", f, err)
	}
}

func TestLoadSavePreservesUnknownJobFields(t *testing.T) {
	s := testStore(t)
	path := s.JobsPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{
  "jobs": [
    {
      "id": "x1",
      "name": "keep-me",
      "prompt": "hi",
      "skills": [],
      "schedule": {"kind": "once", "run_at": "2099-01-01T00:00:00+00:00"},
      "schedule_display": "once",
      "repeat": {"times": 1, "completed": 0},
      "enabled": true,
      "state": "scheduled",
      "created_at": "2026-01-01T00:00:00+00:00",
      "deliver": "local",
      "fire_claim": {"at": "2026-01-01T00:00:00+00:00", "by": "host:abc"},
      "custom_marker": "TESTONLY-preserve",
      "skill_ref_meta": {"from": "old"}
    }
  ],
  "updated_at": "2026-01-01T00:00:00+00:00",
  "top_extra": 42
}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Jobs) != 1 {
		t.Fatalf("jobs=%d", len(f.Jobs))
	}
	j := f.Jobs[0]
	if j.Extra["custom_marker"] == nil || j.Extra["skill_ref_meta"] == nil {
		t.Fatalf("extra missing: %v", j.Extra)
	}
	if f.Extra["top_extra"] == nil {
		t.Fatalf("top extra missing: %v", f.Extra)
	}
	// Mutate a known field and save
	j.Name = "renamed"
	f.Jobs[0] = j
	if err := s.Save(f); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["top_extra"] != float64(42) {
		t.Fatalf("top_extra=%v", doc["top_extra"])
	}
	jobs := doc["jobs"].([]any)
	job := jobs[0].(map[string]any)
	if job["custom_marker"] != "TESTONLY-preserve" {
		t.Fatalf("custom_marker=%v", job["custom_marker"])
	}
	if job["name"] != "renamed" {
		t.Fatalf("name=%v", job["name"])
	}
	if job["fire_claim"] == nil {
		t.Fatal("fire_claim stripped")
	}
}

func TestLoadJobsRawAndRewrite(t *testing.T) {
	s := testStore(t)
	_, err := s.Create(CreateOpts{Prompt: "p", Schedule: "every 1h", Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	jobs, err := s.LoadJobsRaw()
	if err != nil || len(jobs) != 1 {
		t.Fatalf("raw=%v err=%v", jobs, err)
	}
	err = s.RewriteJobsRaw(func(jobs []map[string]any) ([]map[string]any, error) {
		jobs[0]["skills"] = []any{"TESTONLY-skill"}
		jobs[0]["skill"] = "TESTONLY-skill"
		jobs[0]["rewriter_stamp"] = "ok"
		return jobs, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Jobs[0].Skills) != 1 || f.Jobs[0].Skills[0] != "TESTONLY-skill" {
		t.Fatalf("skills=%v", f.Jobs[0].Skills)
	}
	if string(f.Jobs[0].Extra["rewriter_stamp"]) != `"ok"` {
		t.Fatalf("stamp=%s", f.Jobs[0].Extra["rewriter_stamp"])
	}
}

func TestAdvanceNestedLoadSaveNoDeadlock(t *testing.T) {
	s := testStore(t)
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	j, err := s.Create(CreateOpts{Prompt: "p", Schedule: "every 1h", Name: "r", Now: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.AdvanceNextRuns([]string{j.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("advanced=%d", n)
	}
}
