package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCronRearmHealthMatchOfficial(t *testing.T) {
	replayOracleHomeSuite(t, "cron_rearm_health.json")
}

func TestCronStatusHeartbeatHealth(t *testing.T) {
	h := cronHome(t)
	dir := filepath.Join(h, "cron")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().Unix()
	write("ticker_heartbeat", fmt.Sprintf("%d %d", now, os.Getpid()))
	check := func(phrase string) {
		t.Helper()
		code, out, err := run("cron", "status")
		if code != 0 || !strings.Contains(out, phrase) {
			t.Fatalf("want %q in status: %d %q %q", phrase, code, out, err)
		}
	}
	check("an in-process ticker")
	write("ticker_last_error", "0\nPermission denied")
	check("no tick has succeeded yet")
	write("ticker_last_error", "0\nCronTickYielded (stale code: booted on abc, disk is at def)")
	check("STALE code")
	write("ticker_heartbeat", fmt.Sprintf("%d %d", now-1000, os.Getpid()))
	check("Scheduler last ticked")
}
