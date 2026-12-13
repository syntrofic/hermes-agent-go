package computeruse

import (
	"context"
	"encoding/json"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func jsonMarshal(value any) (string, error) {
	encoded, err := json.Marshal(value)
	return string(encoded), err
}

func jsonUnmarshal(data []byte, value any) error { return json.Unmarshal(data, value) }

func envList(env map[string]string) []string { return proc.EnvList(env) }

type commandResult struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

func procRun(ctx context.Context, argv []string, env map[string]string) commandResult {
	result := proc.Run(ctx, proc.Cmd{Argv: argv, Env: envList(env), Timeout: 2 * time.Second, MaxOutput: 4096})
	return commandResult{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: result.ExitCode}
}
