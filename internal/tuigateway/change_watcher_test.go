package tuigateway

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestSkillsChangedAcrossTransports(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	a, b := Conn{}, Conn{}
	events := make(chan any, 12)
	send := func(x any) error { events <- x; return nil }
	endA := a.bindTransport(context.Background(), send)
	endB := b.bindTransport(context.Background(), send)
	defer endB()
	defer endA()
	gatewayWatchers.Lock()
	watcher := gatewayWatchers.active[home]
	gatewayWatchers.Unlock()
	if watcher == nil {
		t.Fatal("no active watcher")
	}
	second := t.TempDir()
	opts := skills.DefaultScanOpts()
	opts.HermesHome = second
	publishSkillScope(opts)
	watcher.poll()
	if len(events) != 0 {
		t.Fatal("first discovery emitted a refresh")
	}
	nested := filepath.Join(second, "skills", "category", "sub", "example")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "SKILL.md"), []byte("# fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	watcher.poll()
	check := func() {
		for i := 0; i < 2; i++ {
			select {
			case e := <-events:
				p := e.(map[string]any)["params"].(map[string]any)
				if p["session_id"] != "" || p["type"] != "skills.changed" || len(p["payload"].(map[string]any)) != 0 {
					t.Fatal(p)
				}
			case <-time.After(time.Second):
				t.Fatal("missing refresh event")
			}
		}
	}
	check()
	watcher.poll()
	if len(events) != 0 {
		t.Fatal("duplicate refresh")
	}
	if err := os.WriteFile(filepath.Join(second, "config.yaml"), []byte("skills:\n  disabled: [example]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	watcher.poll()
	check()
	if err := os.Remove(filepath.Join(nested, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(nested); err != nil {
		t.Fatal(err)
	}
	watcher.poll()
	check()
}
