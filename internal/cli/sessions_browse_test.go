package cli

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionsBrowseFallbackOfficial(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/sessions_views.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Browse []struct {
			Source, Stdout string
			Limit          int
			All            bool
		}
	}
	if err = json.Unmarshal(data, &fixture); err != nil || len(fixture.Browse) == 0 {
		t.Fatalf("fixture: %v", err)
	}
	fixtureHome(t)
	for _, cc := range fixture.Browse {
		var out strings.Builder
		c := &Ctx{Stdin: strings.NewReader("oops\n0\nq\n"), Stdout: &out, Stderr: &out, Args: map[string]any{"limit": cc.Limit, "source": cc.Source, "all": cc.All}}
		code := browseSessions(c, func([]string) error { t.Fatal("relaunch after cancellation"); return nil })
		if code != 0 || out.String() != cc.Stdout {
			t.Errorf("source=%s all=%t: code=%d\ngot %q\nwant %q", cc.Source, cc.All, code, out.String(), cc.Stdout)
		}
	}
	var out strings.Builder
	c := &Ctx{Argv: []string{"--model", "a", "--provider=example", "--safe-mode", "sessions", "browse", "--limit", "2"}, Stdin: strings.NewReader("2\n"), Stdout: &out, Stderr: &out}
	var relaunched []string
	code := browseSessions(c, func(args []string) error { relaunched = args; return nil })
	if code != 0 || !slices.Equal(relaunched, []string{"--model", "a", "--provider=example", "--safe-mode", "--resume", "sess-gamma"}) || !strings.HasSuffix(out.String(), "Resuming session: sess-gamma\n") {
		t.Fatalf("code=%d args=%v out=%q", code, relaunched, out.String())
	}
	if code, so, se := run("sessions", "browse", "--source", "none"); code != 0 || so != "No sessions found.\n" || se != "" {
		t.Fatalf("code %d stdout=%q stderr=%q", code, so, se)
	}
}

func TestSessionsBrowseKeys(t *testing.T) {
	rows := []store.ListEntry{{ID: "id-a", Title: "Alpha", Preview: "First"}, {ID: "id-b", Source: "cli", Preview: "Gamma"}, {ID: "id-c", Title: "Winter", Source: "telegram"}}
	for _, tc := range []struct{ keys, want string }{
		{"\x1b[B\r", "id-b"}, {"\x1bOA\n", "id-c"}, {"GaMmA\n", "id-b"}, {"teld\x7f\r", "id-c"}, {"id-a\x1b\x1b", ""},
		{"no results\r", ""}, {"q", ""}, {"cli\x1b[13;1u", "id-b"}, {"\x1b[A\x1b[B\n", "id-a"},
	} {
		p := sessionPicker{rows: rows}
		p.refilter(true)
		reader := bufio.NewReader(strings.NewReader(tc.keys))
		for {
			key, err := browseReadKey(reader, -1)
			if err != nil {
				t.Fatalf("%q: %v", tc.keys, err)
			}
			if p.key(key) {
				break
			}
		}
		if p.result != tc.want {
			t.Errorf("%q: got %q want %q", tc.keys, p.result, tc.want)
		}
	}
}

func TestSessionsBrowseConfirmedDelete(t *testing.T) {
	p := sessionPicker{rows: []store.ListEntry{{ID: "a", Title: "First\x1b[2J"}, {ID: "b", Title: "Second"}}, status: map[string]string{"a": "interrupted", "b": "error"}}
	calls := 0
	p.remove = func(id string) (bool, error) {
		calls++
		if id != "a" {
			t.Fatalf("wrong target %q", id)
		}
		if calls == 1 {
			return false, &store.ErrSessionWriteGuarded{Msg: "lease"}
		}
		return true, nil
	}
	p.refilter(true)
	draw := func() string {
		var out strings.Builder
		p.draw(&out, 112, 10, time.Unix(1700000000, 0), false)
		return out.String()
	}
	if body := draw(); !strings.Contains(body, " → First") || !strings.Contains(body, "intr") || !strings.Contains(body, "err") || strings.Count(body, "\x1b[2J") != 1 {
		t.Errorf("bad screen %q", body)
	}
	p.key('d')
	if !strings.Contains(draw(), "[y/N]") {
		t.Fatal("missing confirmation")
	}
	p.key('\n')
	if calls != 0 {
		t.Fatal("deleted without y")
	}
	p.key('d')
	p.key('y')
	if len(p.rows) != 2 || !strings.Contains(draw(), "Session is active") {
		t.Fatal("ignored active write guard")
	}
	p.key('d')
	p.key('Y')
	if len(p.rows) != 1 || p.rows[0].ID != "b" || !strings.Contains(draw(), "Deleted.") {
		t.Fatal("failed to remove row")
	}
}
