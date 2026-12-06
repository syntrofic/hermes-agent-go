package auxclient

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

// ResolveOpts overrides a task block for one call (tests / explicit pins).
type ResolveOpts struct {
	Task     string
	Provider string // empty → task / auto
	Model    string
	BaseURL  string
	APIKey   string
	APIMode  string
	// Main is the main-agent runtime used when provider is "auto"/"".
	// Zero value → resolve main via provider.Resolve(Input{}).
	Main *provider.Runtime
	// TaskBlock, when set, skips LoadTask (tests inject a synthetic block).
	TaskBlock *TaskBlock
}

// Resolved is the aux route after task + main inheritance.
type Resolved struct {
	Task     string
	Provider string
	Runtime  provider.Runtime
	Block    TaskBlock
	Effort   string
}

// Resolve picks credentials for an auxiliary task.
//
// Official rules (subset): provider "auto"/"" inherits the main agent route
// (model/provider/base_url/key/api_mode), then applies non-empty task overrides.
// An explicit provider goes through provider.Resolve like the agent loop.
// Task.api_mode forces Runtime.APIMode when non-empty.
func Resolve(opts ResolveOpts) (Resolved, error) {
	task := strings.TrimSpace(opts.Task)
	var block TaskBlock
	if opts.TaskBlock != nil {
		block = *opts.TaskBlock
	} else if task != "" {
		block = LoadTask(task)
	} else {
		block = TaskBlock{Provider: "auto"}
	}

	providerName := first(opts.Provider, block.Provider, "auto")
	model := first(opts.Model, block.Model)
	baseURL := first(opts.BaseURL, block.BaseURL)
	apiKey := first(opts.APIKey, block.APIKey)
	apiMode := first(opts.APIMode, block.APIMode)
	effort := block.ReasoningEffort

	out := Resolved{Task: task, Block: block, Effort: effort}

	if isAuto(providerName) && baseURL == "" {
		main, err := mainRuntime(opts.Main)
		if err != nil {
			return out, err
		}
		rt := *main
		if model != "" {
			rt.Model = model
		}
		if apiKey != "" {
			rt.APIKey = apiKey
		}
		if apiMode != "" {
			rt.APIMode = apiMode
		}
		rt.Requested = first(rt.Requested, rt.Provider, "auto")
		out.Provider = first(rt.Provider, "auto")
		out.Runtime = rt
		return out, nil
	}

	rt, err := provider.Resolve(provider.Input{
		Requested: providerName,
		Model:     model,
		BaseURL:   baseURL,
		APIKey:    apiKey,
	})
	if err != nil {
		return out, err
	}
	if apiMode != "" {
		rt.APIMode = apiMode
	}
	out.Provider = rt.Provider
	out.Runtime = rt
	return out, nil
}

func mainRuntime(override *provider.Runtime) (*provider.Runtime, error) {
	if override != nil {
		cp := *override
		return &cp, nil
	}
	rt, err := provider.Resolve(provider.Input{})
	if err != nil {
		return nil, err
	}
	return &rt, nil
}

func isAuto(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	return p == "" || p == "auto"
}

func first(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
