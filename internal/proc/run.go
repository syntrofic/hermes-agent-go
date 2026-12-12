package proc

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Cmd describes one child process. Every Hermes spawn goes through Run or Start so that
// process-group ownership, timeout teardown and env scrubbing are uniform.
type Cmd struct {
	Argv []string
	Dir  string
	// Env is the complete child environment (KEY=VALUE). nil inherits the process env; build
	// it with ScrubEnv / BuildSubprocessEnv / HermesSubprocessEnv to apply the official policy.
	Env []string
	// Stdin is written to the child and then closed. nil means /dev/null (official
	// stdin=DEVNULL) for Run; Start with nil Stdin and KeepStdin opens a pipe.
	Stdin []byte
	// KeepStdin (Start only) gives the caller Process.Stdin for interactive writes.
	KeepStdin bool
	// Timeout bounds Run (0 = none). On expiry the whole tree is killed and TimedOut is set.
	Timeout time.Duration
	// Grace is how long KillTree waits after SIGTERM before SIGKILL (official 1s).
	Grace time.Duration
	// Drain caps how long Run keeps reading output after the tree is killed (official 1s
	// kill_and_drain): an escaped descendant holding the pipe must not hang the caller.
	Drain time.Duration
	// MaxOutput caps each captured stream in bytes (0 = unlimited); excess is discarded and
	// Result.Truncated is set.
	MaxOutput int
	// PTY runs the child on a pseudo-terminal (stdout and stderr merged into Stdout).
	PTY        bool
	Rows, Cols uint16
	// Setsid detaches the child into its own session (official start_new_session=True);
	// otherwise it still gets its own process group, so teardown never signals the caller.
	Setsid bool
}

// Result is a finished Run.
type Result struct {
	Stdout, Stderr []byte
	// ExitCode follows Python's subprocess returncode: the exit status, or -signal when the
	// child died from a signal. -1 when the child never started.
	ExitCode  int
	TimedOut  bool
	Truncated bool
	Duration  time.Duration
	// Err is a spawn failure (missing executable, bad cwd); exit statuses are not errors.
	Err error
}

const (
	defaultGrace = time.Second
	defaultDrain = time.Second
)

type capWriter struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	max       int
	truncated bool
}

func (w *capWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.max > 0 && w.buf.Len()+len(p) > w.max {
		room := w.max - w.buf.Len()
		if room > 0 {
			w.buf.Write(p[:room])
		}
		w.truncated = true
		return len(p), nil
	}
	w.buf.Write(p)
	return len(p), nil
}

func (w *capWriter) bytes() []byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]byte(nil), w.buf.Bytes()...)
}

// Run executes c to completion: stdin written, stdout/stderr captured, the process tree
// killed on timeout or ctx cancellation (TERM → grace → KILL, escaped descendants swept).
func Run(ctx context.Context, c Cmd) Result {
	t0 := time.Now()
	if len(c.Argv) == 0 {
		return Result{ExitCode: -1, Err: errors.New("proc: empty argv")}
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	stdout := &capWriter{max: c.MaxOutput}
	stderr := &capWriter{max: c.MaxOutput}
	p, err := start(c, stdout, stderr)
	if err != nil {
		return Result{ExitCode: -1, Err: err, Duration: time.Since(t0)}
	}
	done := make(chan struct{})
	var code int
	go func() {
		code, _ = p.Wait()
		close(done)
	}()
	timedOut := false
	select {
	case <-done:
	case <-ctx.Done():
		timedOut = errors.Is(ctx.Err(), context.DeadlineExceeded)
		p.KillTree()
		<-done
	}
	r := Result{
		Stdout: stdout.bytes(), Stderr: stderr.bytes(), ExitCode: code, TimedOut: timedOut,
		Truncated: stdout.truncated || stderr.truncated, Duration: time.Since(t0),
	}
	return r
}

// Process is a started child (Start). The caller must Wait (or KillTree then Wait).
type Process struct {
	Pid int
	// Stdin is set when Cmd.KeepStdin (or the PTY master when Cmd.PTY).
	Stdin io.WriteCloser
	// Stdout/Stderr are set when Start was given no writers; with a PTY, Stdout is the
	// master side carrying both streams and Stderr is nil.
	Stdout, Stderr io.ReadCloser
	// PTY is the master side when Cmd.PTY.
	PTY *os.File

	cmd       *exec.Cmd
	grace     time.Duration
	startTime uint64
	waitOnce  sync.Once
	waitCode  int
	waitErr   error
	exited    chan struct{}
	ptySlave  *os.File
	// ptyCopied is closed when the captured-PTY copier hits EOF/EIO (all slave fds closed).
	ptyCopied chan struct{}
	drain     time.Duration
}

// Start launches c and returns immediately. Stdout/Stderr pipes are exposed unless the
// caller wants them discarded; use Run for captured one-shot execution.
func Start(ctx context.Context, c Cmd) (*Process, error) {
	return StartWithOutput(ctx, c, nil, nil)
}

// StartWithOutput streams to the provided writers and drains them during Wait.
// A nil writer exposes its pipe as in Start. A PTY merges both streams into stdout.
func StartWithOutput(ctx context.Context, c Cmd, stdout, stderr io.Writer) (*Process, error) {
	if len(c.Argv) == 0 {
		return nil, errors.New("proc: empty argv")
	}
	p, err := start(c, stdout, stderr)
	if err != nil {
		return nil, err
	}
	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				p.KillTree()
			case <-p.exited:
			}
		}()
	}
	return p, nil
}

func start(c Cmd, stdout, stderr io.Writer) (*Process, error) {
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	attr := &syscall.SysProcAttr{}
	if c.Setsid || c.PTY {
		attr.Setsid = true
	} else {
		attr.Setpgid = true
	}
	cmd.SysProcAttr = attr
	drain := c.Drain
	if drain <= 0 {
		drain = defaultDrain
	}
	cmd.WaitDelay = drain
	p := &Process{cmd: cmd, grace: c.Grace, exited: make(chan struct{}), drain: drain}
	if p.grace <= 0 {
		p.grace = defaultGrace
	}
	if c.PTY {
		master, slave, err := openPTY(c.Rows, c.Cols)
		if err != nil {
			return nil, err
		}
		cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
		attr.Setctty = true
		attr.Ctty = 0
		p.PTY, p.ptySlave = master, slave
		if stdout != nil {
			p.ptyCopied = make(chan struct{})
			go func() {
				defer close(p.ptyCopied)
				_, _ = io.Copy(stdout, master)
			}()
		} else {
			p.Stdout = master
		}
		p.Stdin = master
		if c.Stdin != nil {
			go func() { _, _ = master.Write(c.Stdin) }()
		}
	} else {
		var err error
		switch {
		case c.Stdin != nil:
			cmd.Stdin = bytes.NewReader(c.Stdin)
		case c.KeepStdin:
			if p.Stdin, err = cmd.StdinPipe(); err != nil {
				return nil, err
			}
		}
		if stdout != nil {
			cmd.Stdout = stdout
		} else if p.Stdout, err = cmd.StdoutPipe(); err != nil {
			return nil, err
		}
		if stderr != nil {
			cmd.Stderr = stderr
		} else if p.Stderr, err = cmd.StderrPipe(); err != nil {
			return nil, err
		}
	}
	if err := cmd.Start(); err != nil {
		if p.PTY != nil {
			_ = p.PTY.Close()
			_ = p.ptySlave.Close()
		}
		return nil, err
	}
	if p.ptySlave != nil {
		_ = p.ptySlave.Close()
	}
	p.Pid = cmd.Process.Pid
	p.startTime, _ = ProcessStartTime(p.Pid)
	return p, nil
}

// Wait waits for the child and returns its Python-style return code.
func (p *Process) Wait() (int, error) {
	p.waitOnce.Do(func() {
		err := p.cmd.Wait()
		p.waitCode, p.waitErr = exitCode(p.cmd, err)
		if p.ptyCopied != nil {
			// Drain what the child wrote before exiting; a descendant still holding the
			// slave open gets the same Drain allowance as pipe-backed output (WaitDelay).
			select {
			case <-p.ptyCopied:
			case <-time.After(p.drain):
			}
			_ = p.PTY.Close()
		}
		close(p.exited)
	})
	<-p.exited
	return p.waitCode, p.waitErr
}

// Exited is closed once Wait has observed the child's exit.
func (p *Process) Exited() <-chan struct{} { return p.exited }

func exitCode(cmd *exec.Cmd, err error) (int, error) {
	st := cmd.ProcessState
	if st == nil {
		return -1, err
	}
	if ws, ok := st.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return -int(ws.Signal()), nil
	}
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) && !errors.Is(err, exec.ErrWaitDelay) {
		return st.ExitCode(), err
	}
	return st.ExitCode(), nil
}

// Signal sends sig to the child's whole process group.
func (p *Process) Signal(sig syscall.Signal) error {
	return syscall.Kill(-p.Pid, sig)
}

// KillTree ports terminal_backends.local._kill_process_group_posix: snapshot descendants,
// SIGTERM the group, wait Grace for the group to vanish, SIGKILL and wait 2s, then SIGKILL
// snapshotted descendants that escaped the group (setsid). A leader whose start time no
// longer matches the spawn baseline (recycled PID) is never group-signalled.
func (p *Process) KillTree() {
	descendants := Descendants(p.Pid)
	pgid, err := syscall.Getpgid(p.Pid)
	if err != nil {
		pgid = p.Pid
	}
	if !p.leaderIsOurs(pgid) {
		sweepEscaped(descendants, pgid)
		return
	}
	if pgid == syscall.Getpgrp() {
		_ = p.cmd.Process.Kill()
		for _, d := range descendants {
			_ = syscall.Kill(d, syscall.SIGKILL)
		}
		return
	}
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err == nil {
		if !p.waitGroupExit(pgid, p.grace) {
			if !p.leaderIsOurs(pgid) {
				return
			}
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			p.waitGroupExit(pgid, 2*time.Second)
		}
	} else if errors.Is(err, syscall.EPERM) {
		_ = p.cmd.Process.Kill()
		for _, d := range descendants {
			_ = syscall.Kill(d, syscall.SIGKILL)
		}
	}
	sweepEscaped(descendants, pgid)
}

func (p *Process) leaderIsOurs(pgid int) bool {
	if p.startTime == 0 {
		return true
	}
	cur, err := ProcessStartTime(pgid)
	if err != nil || cur == 0 {
		return true
	}
	return cur == p.startTime
}

// waitGroupExit polls killpg(pgid, 0) until the group is gone; the leader is reaped by Wait
// running concurrently (a zombie leader keeps the group alive).
func (p *Process) waitGroupExit(pgid int, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for {
		select {
		case <-p.exited:
		default:
		}
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		if err == nil && groupOnlyZombieLeader(p, pgid) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// groupOnlyZombieLeader: the group's only member is our unreaped leader (Wait may not be
// running yet when KillTree is called on a Start()ed process).
func groupOnlyZombieLeader(p *Process, pgid int) bool {
	if pgid != p.Pid || !IsZombie(p.Pid) {
		return false
	}
	for _, m := range GroupMembers(pgid) {
		if m != p.Pid {
			return false
		}
	}
	return true
}

func sweepEscaped(descendants []int, pgid int) {
	for _, d := range descendants {
		if !PidExists(d) || IsZombie(d) {
			continue
		}
		if g, err := syscall.Getpgid(d); err == nil && g == pgid {
			continue
		}
		_ = syscall.Kill(d, syscall.SIGKILL)
	}
}
