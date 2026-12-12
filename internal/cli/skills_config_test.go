package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"golang.org/x/term"
)

func makeSkillConfigHome(t *testing.T) string {
	t.Helper()
	hh := skillUpdateHome(t)
	for _, item := range []string{"alpha/one", "beta/two"} {
		dir := filepath.Join(hh, "skills", item)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		text := "---\nname: " + filepath.Base(item) + "\ndescription: sample skill\n---\n"
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return hh
}

func TestSkillsConfigNumberedSelection(t *testing.T) {
	hh := makeSkillConfigHome(t)
	path := filepath.Join(hh, "config.yaml")
	if err := os.WriteFile(path, []byte("model: demo\nskills:\n  disabled: one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(input, want string) {
		t.Helper()
		var output bytes.Buffer
		ctx := &Ctx{Stdin: strings.NewReader(input), Stdout: &output, Stderr: &output}
		if code := configureSkills(ctx, -1); code != 0 || !strings.Contains(output.String(), want) {
			t.Fatalf("exit %d: %s", code, output.String())
		}
	}
	check("\n1\n1\n\n", "✓ Saved: 2 enabled, 0 disabled (All platforms).")
	check("2\n2\n2\n\n", "✓ Saved: 1 enabled, 1 disabled")
	check("2\n2\n1\nq\n", "No changes.")
	opts := skills.LoadOptsFromConfig(skills.DefaultScanOpts())
	if len(opts.Disabled) > 0 || !slices.Equal(opts.PlatformDisabled["cli"], []string{"two"}) {
		t.Fatal(opts)
	}
	if err := saveDisabledSkills(map[string]bool{"hermes-agent": true, "zeta": true}, ""); err != nil {
		t.Fatal(err)
	}
	if got := skills.LoadOptsFromConfig(skills.DefaultScanOpts()).Disabled; !slices.Equal(got, []string{"zeta"}) {
		t.Fatal(got)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "model: demo") {
		t.Fatal(string(raw), err)
	}
}

func TestSkillsConfigPTY(t *testing.T) {
	if os.Getenv("TEST_SKILLS_TTY") == "1" {
		fd := int(os.Stdin.Fd())
		before, err := term.GetState(fd)
		if err != nil {
			t.Fatal(err)
		}
		if code := cmdSkillsConfig(&Ctx{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}); code != 0 {
			t.Fatal(code)
		}
		after, err := term.GetState(fd)
		if err != nil {
			t.Fatal(err)
		}
		// Darwin sets PENDIN while returning to canonical input. Compare
		// against the kernel's normalized state after applying the original.
		if err := term.Restore(fd, before); err != nil {
			t.Fatal(err)
		}
		normalized, err := term.GetState(fd)
		if err != nil || *normalized != *after {
			t.Fatal("terminal mode was not restored", err)
		}
		return
	}
	hh := makeSkillConfigHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := proc.Start(ctx, proc.Cmd{Argv: []string{os.Args[0], "-test.run=^TestSkillsConfigPTY$"}, PTY: true, Rows: 20, Cols: 90,
		Env: []string{"TEST_SKILLS_TTY=1", "HERMES_HOME=" + hh, "HOME=" + filepath.Dir(hh), "PATH=/usr/bin:/bin", "TERM=xterm-256color", "NO_COLOR=1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.PTY.Close()
	if _, err := io.WriteString(p.Stdin, "2\n2\n"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	sent := false
	for {
		buf := make([]byte, 4096)
		n, err := p.Stdout.Read(buf)
		out.Write(buf[:n])
		if !sent && strings.Contains(out.String(), "SPACE toggle") {
			if _, err := io.WriteString(p.Stdin, "\x1b[B \r"); err != nil {
				t.Fatal(err)
			}
			sent = true
		}
		if err != nil {
			break
		}
	}
	if code, err := p.Wait(); err != nil || code != 0 || !sent || !strings.Contains(out.String(), "✓ Saved: 1 enabled, 1 disabled") {
		t.Fatalf("exit %d %v: %s", code, err, out.String())
	}
	if got := skills.LoadOptsFromConfig(skills.DefaultScanOpts()).PlatformDisabled["cli"]; !slices.Equal(got, []string{"two"}) {
		t.Fatal(got)
	}
}
