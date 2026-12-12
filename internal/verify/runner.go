package verify

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

const (
	DefaultPhaseTimeout = 600 * time.Second
	DefaultReadyTimeout = 60 * time.Second
	tailChars           = 2000
)

type Options struct {
	Phases                     []string
	PhaseTimeout, ReadyTimeout time.Duration
	SkipStart                  bool
	Port                       int
}

type Phase struct {
	Phase    string  `json:"phase"`
	Command  string  `json:"command"`
	ExitCode *int    `json:"exitCode"`
	Duration float64 `json:"duration"`
	OK       bool    `json:"ok"`
	TimedOut bool    `json:"timedOut"`
	Output   string  `json:"outputTail"`
}

type Readiness struct {
	URL        string  `json:"url"`
	Ready      bool    `json:"ready"`
	StatusCode *int    `json:"statusCode"`
	Duration   float64 `json:"duration"`
	Error      *string `json:"error"`
	Output     string  `json:"outputTail"`
}

func (r Readiness) Status() string {
	if r.Ready && r.StatusCode != nil {
		return fmt.Sprintf("ready (HTTP %d)", *r.StatusCode)
	}
	if r.Error != nil && *r.Error != "" {
		return "not ready (" + *r.Error + ")"
	}
	return "not ready (timeout)"
}

type Result struct {
	Recipe    string     `json:"recipe"`
	OK        bool       `json:"ok"`
	Phases    []Phase    `json:"phases"`
	Readiness *Readiness `json:"readiness"`
}

// A proc.Process drains stdout/stderr into one shared pipe for this writer.
// Keep enough bytes to handle both CRLF and 4-byte code points at the cut.
type tailBuffer struct{ data []byte }

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	const capBytes = 4*tailChars + 4
	if n >= capBytes {
		b.data = append(b.data[:0], p[n-capBytes:]...)
	} else {
		if extra := len(b.data) + n - capBytes; extra > 0 {
			b.data = b.data[:copy(b.data, b.data[extra:])]
		}
		b.data = append(b.data, p...)
	}
	return n, nil
}
func (b *tailBuffer) String() string {
	text := strings.ReplaceAll(strings.ReplaceAll(string(b.data), "\r\n", "\n"), "\r", "\n")
	chars := []rune(text)
	if len(chars) > tailChars {
		chars = chars[len(chars)-tailChars:]
	}
	return string(chars)
}

func runCmd(root, command string, buf *tailBuffer, grace time.Duration) (*proc.Process, error) {
	return proc.StartWithOutput(context.Background(), proc.Cmd{
		Argv: []string{"/bin/sh", "-c", command}, Dir: root, Setsid: true, Grace: grace,
		Env: proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), map[string]string{"PWD": root})),
	}, buf, buf)
}

func duration(start time.Time) float64 {
	return math.RoundToEven(time.Since(start).Seconds()*1000) / 1000
}

func runPhase(ctx context.Context, phase, command, root string, timeout time.Duration) Phase {
	result := Phase{Phase: phase, Command: command}
	var buf tailBuffer
	start := time.Now()
	child, err := runCmd(root, command, &buf, 200*time.Millisecond)
	if err != nil {
		result.Output = err.Error()
		result.ExitCode = ptr(-1)
	} else {
		go child.Wait()
		timer := time.NewTimer(timeout)
		select {
		case <-child.Exited():
		case <-ctx.Done():
			child.KillTree()
		case <-timer.C:
			result.TimedOut = true
			child.KillTree()
		}
		timer.Stop()
		code, _ := child.Wait()
		if !result.TimedOut {
			result.ExitCode = &code
			result.OK = code == 0 && ctx.Err() == nil
		}
		result.Output = buf.String()
	}
	result.Duration = duration(start)
	return result
}

func poll(ctx context.Context, r *Readiness, timeout time.Duration) {
	if timeout <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// Readiness is a reachability test against the loopback server. A response
	// of any status is enough. Never follow a redirect outside that server.
	client, err := httpx.New(httpx.Options{NoProxyEnv: true, Timeout: 5 * time.Second})
	if err != nil {
		r.Error = ptr(err.Error())
		return
	}
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.HTTP.CloseIdleConnections()
	for ctx.Err() == nil {
		req, err := client.NewRequest(ctx, http.MethodGet, r.URL, nil)
		if err != nil {
			r.Error = ptr(err.Error())
			return
		}
		response, err := client.Do(req)
		if err == nil {
			response.Body.Close()
			r.Ready = true
			r.StatusCode = &response.StatusCode
			r.Error = nil
			return
		}
		r.Error = ptr(err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func startApp(ctx context.Context, root string, r *Recipe, o Options) *Readiness {
	port := o.Port
	if port == 0 && r.Port != nil {
		port = *r.Port
	}
	if port == 0 {
		port = 8000
	}
	ready := &Readiness{URL: fmt.Sprintf("http://127.0.0.1:%d%s", port, r.Readiness)}
	var buf tailBuffer
	started := time.Now()
	server, err := runCmd(root, *r.Start, &buf, 10*time.Second)
	if err != nil {
		ready.Error = ptr(err.Error())
	} else {
		go server.Wait()
		poll(ctx, ready, o.ReadyTimeout)
		server.KillTree()
		server.Wait()
		ready.Output = buf.String()
	}
	ready.Duration = duration(started)
	return ready
}

func composeReason(ctx context.Context, root string) string {
	result := proc.Run(ctx, proc.Cmd{
		Argv: []string{"docker", "compose", "ps", "--status", "running", "--format", "{{.Name}}"},
		Dir:  root, Env: proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), map[string]string{"PWD": root})),
		Timeout: 15 * time.Second, MaxOutput: 1 << 20,
	})
	if errors.Is(result.Err, exec.ErrNotFound) {
		return ""
	}
	if result.TimedOut {
		return "docker compose ps timed out after 15s; live containers cannot be ruled out"
	}
	if result.Err != nil {
		return "docker compose ps failed: " + result.Err.Error()
	}
	if result.ExitCode != 0 {
		detail := strings.TrimSpace(string(result.Stderr))
		if detail == "" {
			detail = strings.TrimSpace(string(result.Stdout))
		}
		if detail == "" {
			detail = "no output"
		}
		return fmt.Sprintf("docker compose ps failed (exit %d): %s", result.ExitCode, detail[strings.LastIndex(detail, "\n")+1:])
	}
	var names []string
	for line := range strings.SplitSeq(string(result.Stdout), "\n") {
		if s := strings.TrimSpace(line); s != "" {
			names = append(names, s)
		}
	}
	if len(names) > 0 {
		return "this compose project already has running container(s): " + strings.Join(names, ", ")
	}
	if result.Truncated {
		return "docker compose ps output truncated; live containers cannot be ruled out"
	}
	return ""
}

// Run is invoked only by explicit hermes verify, never by detection, prompt
// construction or a tool. Phases execute in order even when flags are repeated.
func Run(ctx context.Context, root string, r *Recipe, o Options) Result {
	out := Result{Recipe: r.Name, OK: true, Phases: []Phase{}}
	selected := func(phase string) bool { return len(o.Phases) == 0 || slices.Contains(o.Phases, phase) }
	start := selected("start") && !o.SkipStart
	if r.Kind == "compose" && (start || selected("build")) {
		if reason := composeReason(ctx, root); reason != "" {
			command := "docker compose build"
			if len(r.Build) > 0 {
				command = r.Build[0]
			}
			refusal := "Refusing to run: " + reason + ". `docker compose build` + `up` would replace live containers on an image-hash change, destroying any container-local state they carry. If you intend to rebuild this live deployment, run `docker compose build`/`up` yourself."
			out.Phases = append(out.Phases, Phase{Phase: "build", Command: command, ExitCode: ptr(1), Output: refusal})
			out.OK = false
			return out
		}
	}
	for _, phase := range []struct {
		name     string
		commands []string
	}{{"bootstrap", r.Bootstrap}, {"build", r.Build}, {"test", r.Test}} {
		if !selected(phase.name) {
			continue
		}
		for _, command := range phase.commands {
			if ctx.Err() != nil {
				out.OK = false
				return out
			}
			step := runPhase(ctx, phase.name, command, root, o.PhaseTimeout)
			out.Phases = append(out.Phases, step)
			if !step.OK {
				out.OK = false
				return out
			}
		}
	}
	if start && r.Start != nil && ctx.Err() == nil {
		out.Readiness = startApp(ctx, root, r, o)
		out.OK = out.Readiness.Ready
	}
	if ctx.Err() != nil {
		out.OK = false
	}
	return out
}
