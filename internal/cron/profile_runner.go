package cron

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

// ProfileRunner executes a claimed job in the owning profile, keeping the
// dashboard's API credentials, working directory and process settings out.
type ProfileRunner struct {
	Home      string
	childArgs []string
}

func (p ProfileRunner) Run(ctx context.Context, j Job) (RunResult, error) {
	var out RunResult
	bin, e := os.Executable()
	if e != nil {
		return out, e
	}
	args := p.childArgs
	if len(args) == 0 {
		args = []string{"cron", "worker-exec"}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = p.Home
	env := map[string]string{"HERMES_HOME": p.Home, "HERMES_SESSION_SOURCE": "cron", "HERMES_CRON_SESSION": "1"}
	for _, k := range []string{"HOME", "LANG", "LC_ALL", "LC_CTYPE", "TMPDIR", "PATH", "TZ", "USER", "LOGNAME"} {
		if v, ok := os.LookupEnv(k); ok {
			env[k] = v
		}
	}
	cmd.Env = proc.EnvList(env)
	data, e := marshalJob(j)
	if e != nil {
		return out, e
	}
	cmd.Stdin = bytes.NewReader(data)
	result, e := cmd.Output()
	if e != nil {
		return out, fmt.Errorf("cron worker: %w", e)
	}
	if e = json.Unmarshal(result, &out); e != nil {
		return RunResult{}, errors.New("invalid cron worker response")
	}
	return out, nil
}

// ExecuteClaimed consumes a snapshot via the parent pipe. Validate ownership
// against jobs.json before starting any script or model call.
func ExecuteClaimed(ctx context.Context, input io.Reader, output io.Writer) int {
	home := os.Getenv("HERMES_HOME")
	if !filepath.IsAbs(home) || os.Getenv("HERMES_SESSION_SOURCE") != "cron" {
		return 2
	}
	data, e := io.ReadAll(io.LimitReader(input, 8<<20))
	var job Job
	if e != nil || unmarshalJob(data, &job) != nil || !safeComponent(job.ID) {
		return 2
	}
	store := NewStore(home)
	current, e := store.Get(job.ID)
	owner := fireClaimOwner(job.FireClaim)
	if e != nil || owner == "" || owner != fireClaimOwner(current.FireClaim) || !claimIsLive(current.FireClaim, store.now(), FireClaimTTL) {
		return 2
	}
	job.FireClaim = current.FireClaim
	a, _ := marshalJob(job)
	b, _ := marshalJob(current)
	if !bytes.Equal(a, b) {
		return 2
	}
	result, e := (DefaultRunner{Home: home}).Run(ctx, current)
	if e != nil {
		result.ExitCode = 1
		result.Error = e.Error()
	}
	if json.NewEncoder(output).Encode(result) != nil {
		return 1
	}
	return 0
}
