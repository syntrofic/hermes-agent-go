package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func TestMCPPickerPTY(t *testing.T) {
	if os.Getenv("TESTONLY_MCP_PICKER") == "yes" {
		if code := Run([]string{"mcp", "picker"}, os.Stdout, os.Stderr); code != 0 {
			t.Fatal(code)
		}
		return
	}
	dir := t.TempDir()
	catalog := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("mcp_servers:\n  sample:\n    command: echo\n    disabled: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	p, err := proc.Start(ctx, proc.Cmd{Argv: []string{os.Args[0], "-test.run=^TestMCPPickerPTY$"}, PTY: true, Rows: 20, Cols: 110,
		Env: []string{"TESTONLY_MCP_PICKER=yes", "HERMES_HOME=" + dir, "HOME=" + dir, "HERMES_OPTIONAL_MCPS=" + catalog, "PATH=/usr/bin:/bin", "TERM=xterm", "NO_COLOR=1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.PTY.Close()
	var buf bytes.Buffer
	state := 0
	for {
		b := make([]byte, 4096)
		n, e := p.Stdout.Read(b)
		buf.Write(b[:n])
		s := buf.String()
		if state == 0 && strings.Contains(s, "custom — disabled") {
			_, _ = io.WriteString(p.Stdin, "\r")
			state++
		}
		if state == 1 && strings.Contains(s, "Action for 'sample'") {
			_, _ = io.WriteString(p.Stdin, "j\r")
			state++
		}
		if state == 2 && strings.Contains(s, "custom — enabled") {
			_, _ = io.WriteString(p.Stdin, "q")
			state++
		}
		if e != nil {
			break
		}
	}
	if rc, e := p.Wait(); e != nil || rc != 0 || state != 3 {
		t.Fatalf("PTY exit %d, %v, %s", rc, e, buf.String())
	}
	data, _ := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if strings.Contains(string(data), "disabled: true") || !strings.Contains(string(data), "enabled: true") {
		t.Fatal(string(data))
	}
}
