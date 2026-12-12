package logs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type streamWriter struct {
	strings.Builder
	onOutput func(string)
}

func (s *streamWriter) Write(p []byte) (int, error) { return s.WriteString(string(p)) }
func (s *streamWriter) WriteString(line string) (int, error) {
	n, err := s.Builder.WriteString(line)
	s.onOutput(line)
	return n, err
}

func TestFollowFiltersAndInterrupt(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	home := filepath.Join(root, ".hermes")
	t.Setenv("HERMES_HOME", home)
	if err := os.MkdirAll(filepath.Join(home, "logs"), 0700); err != nil {
		t.Fatal(err)
	}
	_, path, _ := FilePath("agent")
	const old = "2026-12-01 07:11:04 ERROR tools.file: before id=123\n"
	const next = "2026-12-01 07:11:05 WARNING tools.file: new id=123\n"
	const final = " traceback\n"
	if err := os.WriteFile(path, []byte(old+old), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	w := &streamWriter{}
	w.onOutput = func(s string) {
		if strings.Contains(s, "Ctrl+C") {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			_, err = fmt.Fprint(f, " continuation before new record\n2026-12-01 07:11:04 INFO tools.file: skip id=123\n hidden\n2026-12-01 07:11:04 ERROR cli: skip id=123\n2026-12-01 07:11:04 ERROR tools.file: skip id=456\n", next, final)
			if err != nil {
				t.Fatal(err)
			}
		} else if s == final {
			cancel()
		}
	}
	code := Follow(ctx, w, Options{NumLines: 1, Level: "warning", Session: "123", Component: "tools"})
	golden, err := os.ReadFile("../../testdata/golden/oracle/logs_follow.txt")
	if err != nil {
		t.Fatal(err)
	}
	want := string(golden)
	if code != 0 || w.String() != want {
		t.Fatalf("exit %d\ngot %q\nwant %q", code, w.String(), want)
	}
}

func TestTailChunkBoundaries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.log")
	line := strings.Repeat("日志", 13000)
	if err := os.WriteFile(path, []byte(strings.Repeat("old\n", 270000)+line+"\n   \nlast\xff"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readLastN(path, 2)
	if err != nil || len(got) != 2 || got[0] != line+"\n" || got[1] != "last\ufffd\n" {
		t.Fatalf("lines=%d err=%v", len(got), err)
	}
}

func TestExtremeLineCounts(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	if got := last([]string{"one"}, -maxInt-1); len(got) != 0 {
		t.Fatal(got)
	}
	name := filepath.Join(t.TempDir(), "agent.log")
	if err := os.WriteFile(name, []byte(strings.Repeat("x", 1<<20)+"\nlast\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readLastN(name, maxInt)
	if err != nil || len(got) != 2 || got[1] != "last\n" {
		t.Fatalf("lines=%d err=%v", len(got), err)
	}
}
