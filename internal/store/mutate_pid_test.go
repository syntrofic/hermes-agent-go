package store

import (
	"fmt"
	"os/exec"
	"testing"
)

func TestStaleHolderTracksOtherLocalPID(t *testing.T) {
	cmd := exec.Command("cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	holder := fmt.Sprintf("test:pid=%d:session", cmd.Process.Pid)
	if staleHolder(holder, 100, 1) {
		t.Error("live process marked stale")
	}
	in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if !staleHolder(holder, 100, 1) {
		t.Error("reaped process retained its lock")
	}
}
