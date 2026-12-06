package auxclient

import (
	"context"
	"fmt"
	"strings"
)

// CallWithRecovery runs Call on the primary route, then each fallback_chain entry
// until one succeeds. Transient retries / parameter rungs / pool rotation remain leftover.
func CallWithRecovery(ctx context.Context, opts CallOpts) (CallResult, error) {
	primary, err := Call(ctx, opts)
	if err == nil {
		return primary, nil
	}
	firstErr := err

	// Prefer injected TaskBlock; else reload from opts after primary resolve.
	block := opts.TaskBlock
	if block == nil {
		res, rerr := Resolve(opts.ResolveOpts)
		if rerr == nil {
			b := res.Block
			block = &b
		}
	}
	if block == nil || len(block.FallbackChain) == 0 {
		return primary, firstErr
	}

	var lastErr error = firstErr
	for i, entry := range block.FallbackChain {
		fb := opts
		// Reuse injected Client when present (tests); production leaves Client nil so Dial runs.
		fb.TaskBlock = &TaskBlock{
			Provider:        first(entry.Provider, "auto"),
			Model:           entry.Model,
			BaseURL:         entry.BaseURL,
			APIKey:          entry.APIKey,
			APIMode:         entry.APIMode,
			TimeoutSec:      block.TimeoutSec,
			ReasoningEffort: block.ReasoningEffort,
		}
		// Explicit provider so Resolve does not inherit failed main.
		fb.Provider = fb.TaskBlock.Provider
		fb.Model = entry.Model
		fb.BaseURL = entry.BaseURL
		fb.APIKey = entry.APIKey
		fb.APIMode = entry.APIMode
		out, err := Call(ctx, fb)
		if err == nil {
			return out, nil
		}
		lastErr = fmt.Errorf("fallback[%d] %s: %w", i, strings.TrimSpace(entry.Provider), err)
	}
	return CallResult{}, fmt.Errorf("aux recovery exhausted after primary error (%v): %w", firstErr, lastErr)
}
