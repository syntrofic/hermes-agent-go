package proc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSplitCommandLineMatchesOfficial(t *testing.T) {
	var cases []struct {
		In    string   `json:"in"`
		Want  []string `json:"want"`
		Error *string  `json:"error"`
	}
	loadJSON(t, "../../testdata/golden/oracle/proc_shlex.json", &cases)
	for _, c := range cases {
		got, err := SplitCommandLine(c.In)
		if c.Error != nil {
			if err == nil || err.Error() != *c.Error {
				t.Errorf("%q: err %v want %s", c.In, err, *c.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: unexpected %v", c.In, err)
			continue
		}
		if len(got) == 0 && len(c.Want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, c.Want) {
			t.Errorf("%q: got %q want %q", c.In, got, c.Want)
		}
	}
}

func TestRunCapturesStreamsStdinAndExitCode(t *testing.T) {
	r := Run(context.Background(), Cmd{
		Argv:  []string{"sh", "-c", "read x; echo out:$x; echo err >&2; exit 3"},
		Stdin: []byte("hello\n"),
	})
	if r.Err != nil || r.ExitCode != 3 || string(r.Stdout) != "out:hello\n" || string(r.Stderr) != "err\n" || r.TimedOut {
		t.Fatalf("%+v", r)
	}
	// nil stdin is /dev/null: read hits EOF at once instead of blocking.
	r = Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "cat; echo done"}, Timeout: 5 * time.Second})
	if string(r.Stdout) != "done\n" || r.TimedOut {
		t.Fatalf("%+v", r)
	}
}

func TestRunSignalExitIsNegativeLikePython(t *testing.T) {
	r := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "kill -TERM $$"}})
	if r.ExitCode != -int(syscall.SIGTERM) {
		t.Fatalf("exit %d", r.ExitCode)
	}
}

func TestRunMissingExecutableIsSpawnError(t *testing.T) {
	r := Run(context.Background(), Cmd{Argv: []string{"/nonexistent/hermes-proc-test"}})
	if r.Err == nil || r.ExitCode != -1 {
		t.Fatalf("%+v", r)
	}
}

func pidAlive(pid int) bool { return PidExists(pid) && !IsZombie(pid) }

func readPid(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(path); err == nil && strings.HasSuffix(string(b), "\n") {
			n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
			return n
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no pid in %s", path)
	return 0
}

func TestRunTimeoutKillsWholeGroupAndEscapees(t *testing.T) {
	// Use a helper subprocess so this actually exercises setsid on macOS, where
	// there is no setsid executable. Record the PID only after a successful spawn.
	if os.Getenv("HERMES_TEST_SPAWN_TREE") == "1" {
		for _, name := range []string{"grand", "escaped"} {
			cmd := exec.Command("sleep", "60")
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: name == "escaped"}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(name, []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		time.Sleep(60 * time.Second)
		return
	}
	dir := t.TempDir()
	grand := filepath.Join(dir, "grand")
	escaped := filepath.Join(dir, "escaped")
	t0 := time.Now()
	done := make(chan Result)
	go func() {
		done <- Run(context.Background(), Cmd{
			Argv: []string{os.Args[0], "-test.run=^TestRunTimeoutKillsWholeGroupAndEscapees$"},
			Dir:  dir, Env: append(os.Environ(), "HERMES_TEST_SPAWN_TREE=1"), Timeout: 700 * time.Millisecond,
		})
	}()
	g, e := readPid(t, grand), readPid(t, escaped)
	r := <-done
	if !r.TimedOut || time.Since(t0) > 6*time.Second {
		t.Fatalf("timedout=%v after %v", r.TimedOut, time.Since(t0))
	}
	time.Sleep(100 * time.Millisecond)
	if pidAlive(g) {
		t.Fatalf("grandchild %d survived the group kill", g)
	}
	if pidAlive(e) {
		t.Fatalf("setsid escapee %d survived the sweep", e)
	}
}

func TestKillTreeEscalatesToSigkillAfterGrace(t *testing.T) {
	p, err := Start(context.Background(), Cmd{Argv: []string{"sh", "-c", "trap '' TERM; echo ready; while :; do sleep 0.05; done"}, Grace: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(p.Stdout).ReadString('\n')
	if line != "ready\n" {
		t.Fatalf("got %q", line)
	}
	go p.Wait()
	t0 := time.Now()
	p.KillTree()
	code, _ := p.Wait()
	if code != -int(syscall.SIGKILL) {
		t.Fatalf("code %d", code)
	}
	if el := time.Since(t0); el < 250*time.Millisecond || el > 4*time.Second {
		t.Fatalf("escalation took %v", el)
	}
}

func TestStartInteractiveStdinAndContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	p, err := Start(ctx, Cmd{Argv: []string{"cat"}, KeepStdin: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Stdin.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(p.Stdout).ReadString('\n')
	if line != "ping\n" {
		t.Fatalf("got %q", line)
	}
	cancel()
	code, _ := p.Wait()
	if code >= 0 {
		t.Fatalf("cancelled cat exit %d", code)
	}
}

func TestPTYIsATerminalWithWindowSize(t *testing.T) {
	r := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "test -t 0 && test -t 1 && echo tty; stty size"}, PTY: true, Rows: 33, Cols: 101, Timeout: 5 * time.Second})
	out := strings.ReplaceAll(string(r.Stdout), "\r", "")
	if r.ExitCode != 0 || !strings.Contains(out, "tty\n") || !strings.Contains(out, "33 101") {
		t.Fatalf("%q %+v", out, r)
	}
}

func TestPTYStartResizeAndInput(t *testing.T) {
	p, err := Start(context.Background(), Cmd{Argv: []string{"sh", "-c", "read x; stty size; echo got:$x"}, PTY: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Resize(40, 120); err != nil {
		t.Fatal(err)
	}
	_, _ = p.Stdin.Write([]byte("abc\n"))
	var all strings.Builder
	sc := bufio.NewScanner(p.Stdout)
	for sc.Scan() {
		all.WriteString(sc.Text() + "\n")
		if strings.Contains(sc.Text(), "got:") {
			break
		}
	}
	p.Wait()
	s := strings.ReplaceAll(all.String(), "\r", "")
	if !strings.Contains(s, "40 120") || !strings.Contains(s, "got:abc") {
		t.Fatalf("%q", s)
	}
}

func TestRunMaxOutputTruncates(t *testing.T) {
	r := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "head -c 5000 /dev/zero"}, MaxOutput: 100})
	if len(r.Stdout) != 100 || !r.Truncated {
		t.Fatalf("len %d trunc %v", len(r.Stdout), r.Truncated)
	}
}

func TestRunUsesScrubbedEnv(t *testing.T) {
	h := fakeHost(map[string]string{"HOME": t.TempDir(), "HERMES_HOME": filepath.Join(t.TempDir(), "hh")})
	env := h.ScrubEnv(map[string]string{"PATH": "/usr/bin:/bin", "OPENAI_API_KEY": "TESTONLY-x", "KEEP": "1"}, nil)
	r := Run(context.Background(), Cmd{Argv: []string{"sh", "-c", "echo ${OPENAI_API_KEY:-unset} $KEEP"}, Env: EnvList(env)})
	if string(r.Stdout) != "unset 1\n" {
		t.Fatalf("%q", r.Stdout)
	}
}

func TestPidHelpers(t *testing.T) {
	if !PidExists(os.Getpid()) || IsZombie(os.Getpid()) {
		t.Fatal("self")
	}
	if st, err := ProcessStartTime(os.Getpid()); err != nil || st == 0 {
		t.Fatal(st, err)
	}
	if PidExists(0) || PidExists(-1) {
		t.Fatal("nonpositive")
	}
	_ = json.Valid
}

func TestChildProcessInfo(t *testing.T) {
	if os.Getenv("HERMES_TEST_PROC_INFO") == "1" {
		var b [1]byte
		os.Stdin.Read(b[:])
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestChildProcessInfo$", "--", "two words", "", "end")
	cmd.Env = []string{"HERMES_TEST_PROC_INFO=1", "HERMES_HOME=/tmp/space and=equals"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); cmd.Process.Kill(); cmd.Wait() }()
	pid := cmd.Process.Pid
	if got := ProcessArgv(pid); !slices.Equal(got, cmd.Args) {
		t.Fatalf("child argv = %q, want %q", got, cmd.Args)
	}
	if got := ProcessEnv(pid, "HERMES_HOME"); got != "/tmp/space and=equals" {
		t.Fatalf("child HERMES_HOME = %q", got)
	}
	if !slices.Contains(Descendants(os.Getpid()), pid) || !slices.Contains(GroupMembers(pid), pid) {
		t.Fatal("child missing from descendants or its group")
	}
	peers := PeerPIDs()
	if !slices.Contains(peers, pid) || slices.Contains(peers, os.Getpid()) || slices.Contains(peers, os.Getppid()) {
		t.Fatal("unexpected self, ancestor or child filtering")
	}
	stdin.Close()
	deadline := time.Now().Add(3 * time.Second)
	for !IsZombie(pid) {
		if time.Now().After(deadline) {
			t.Fatal("exited child was not identified as a zombie before wait")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartWithOutputDrainsBeforeWaitReturns(t *testing.T) {
	for _, pty := range []bool{false, true} {
		var stdout, stderr bytes.Buffer
		p, err := StartWithOutput(context.Background(), Cmd{
			Argv: []string{"sh", "-c", "printf out; printf err >&2"}, PTY: pty,
		}, &stdout, &stderr)
		if err != nil {
			t.Fatal(err)
		}
		if code, err := p.Wait(); err != nil || code != 0 {
			t.Fatalf("wait: %d, %v", code, err)
		}
		wantOut, wantErr := "out", "err"
		if pty {
			wantOut, wantErr = "outerr", ""
		}
		if stdout.String() != wantOut || stderr.String() != wantErr {
			t.Fatalf("PTY=%v: stdout %q, stderr %q", pty, stdout.String(), stderr.String())
		}
	}
}
