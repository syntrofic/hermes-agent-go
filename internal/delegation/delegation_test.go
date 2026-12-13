package delegation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, home, body string) {
	t.Helper()
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestConfigDefaultsAndProfileIsolation(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	if got := Config(a); got.MaxSpawnDepth != 1 || got.MaxConcurrentChildren != 10 {
		t.Fatalf("defaults = %+v", got)
	}
	writeConfig(t, a, "delegation:\n  max_spawn_depth: 4\n  max_concurrent_children: 2\n")
	writeConfig(t, b, "delegation:\n  max_spawn_depth: broken\n  max_concurrent_children: invalid\n")
	if got := Config(a); got.MaxSpawnDepth != 4 || got.MaxConcurrentChildren != 2 {
		t.Fatalf("profile A = %+v", got)
	}
	if got := Config(b); got.MaxSpawnDepth != 1 || got.MaxConcurrentChildren != 10 {
		t.Fatalf("profile B = %+v", got)
	}
}

func TestPauseAndAcquireAreProfileScoped(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	writeConfig(t, a, "delegation:\n  max_concurrent_children: 1\n")
	writeConfig(t, b, "delegation:\n  max_concurrent_children: 1\n")
	SetPaused(a, true)
	t.Cleanup(func() { SetPaused(a, false) })
	if !IsPaused(a) || IsPaused(b) {
		t.Fatal("pause leaked between profiles")
	}
	if _, err := Acquire(a, 0, 1); !errors.Is(err, ErrPaused) {
		t.Fatalf("paused acquire = %v", err)
	}
	release, err := Acquire(b, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if Active(b) != 1 {
		t.Fatal("child slot was not recorded")
	}
	if _, err := Acquire(b, 0, 1); !errors.Is(err, ErrConcurrency) {
		t.Fatalf("concurrent acquire = %v", err)
	}
	release()
	release()
	if Active(b) != 0 {
		t.Fatal("child slot leaked")
	}
}

func TestGateDepthAndFloor(t *testing.T) {
	home := t.TempDir()
	writeConfig(t, home, "delegation:\n  max_spawn_depth: 2\n")
	if err := Gate(home, 1, 0); err != nil {
		t.Fatal(err)
	}
	if err := Gate(home, 2, 0); !errors.Is(err, ErrDepth) {
		t.Fatalf("depth gate = %v", err)
	}
	writeConfig(t, home, "delegation:\n  max_spawn_depth: 0\n  max_concurrent_children: -4\n")
	if got := Config(home); got.MaxSpawnDepth != 1 || got.MaxConcurrentChildren != 1 {
		t.Fatalf("limit floors = %+v", got)
	}
}
