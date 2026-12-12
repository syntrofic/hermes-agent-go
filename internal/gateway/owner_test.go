package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func TestOwnerRecordLifetime(t *testing.T) {
	root := isolateHome(t)
	cleanup, err := PublishOwner(root)
	if err != nil {
		t.Fatal(err)
	}
	snap := ProbeHome(root)
	if !snap.Running || snap.PIDs[0] != os.Getpid() {
		t.Fatal("new owner not live")
	}
	if _, err := StopManual(root, time.Millisecond); err == nil {
		t.Fatal("must never target this process")
	}
	cleanup()
	if ProbeHome(root).Running {
		t.Fatal("stale pid file after cleanup")
	}
	cleanup, err = PublishOwner(root)
	if err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(root, "next")
	if err := os.WriteFile(replacement, []byte("1234"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, pidPath(root)); err != nil {
		t.Fatal(err)
	}
	cleanup()
	data, err := os.ReadFile(pidPath(root))
	if err != nil || string(data) != "1234" {
		t.Fatal("removed successor pid file")
	}
}

func TestOwnerRejectsRecycledPID(t *testing.T) {
	root := isolateHome(t)
	start, err := proc.ProcessStartTime(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	stale := fmt.Sprintf(`{"kind":"hermes-gateway","pid":%d,"start_time":%d}`, os.Getpid(), start+1)
	if err := os.WriteFile(pidPath(root), []byte(stale), 0600); err != nil {
		t.Fatal(err)
	}
	if ProbeHome(root).Running {
		t.Fatal("recycled pid reported live")
	}
	if stopped, err := StopManual(root, time.Millisecond); err != nil || stopped {
		t.Fatal("recycled pid treated as target")
	}
}
