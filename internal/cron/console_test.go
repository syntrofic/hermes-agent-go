package cron

import (
	"testing"
	"time"
)

func TestConsoleSchedule(t *testing.T) {
	s := NewStore(t.TempDir())
	next := formatISO(time.Now().UTC().Add(time.Hour))
	j := Job{ID: "abcdef123456", Name: "console-job", State: "scheduled", Enabled: true, NextRunAt: next, Schedule: Schedule{Kind: "interval", Minutes: 60}}
	if err := s.Save(File{Jobs: []Job{j}}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		got, err := s.ConsoleChange("run", j.Name, "", false)
		if err != nil || got.ManualRunRestoreAt != next || !ExtraFireQueued(got) {
			t.Fatalf("trigger attempt %d: %v %+v", i, err, got)
		}
	}
	if paused, err := s.ConsoleChange("pause", j.ID, "", false); err != nil || paused.Enabled || paused.PausedReason != "paused from hermes console" {
		t.Fatal(paused, err)
	}
	if _, err := s.ConsoleChange("run", j.ID, "", false); err == nil || err.Error() != NotRunnableError {
		t.Fatal(err)
	}
	if resumed, err := s.ConsoleChange("resume", j.ID, "", false); err != nil || !resumed.Enabled {
		t.Fatal(resumed, err)
	}
}
