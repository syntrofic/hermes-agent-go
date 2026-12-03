// Package cli wires the hermes command tree (driven by the upstream argparse
// spec) to command implementations.
package cli

import (
	_ "embed"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
)

//go:embed cli_spec.json
var specJSON []byte

var (
	specOnce sync.Once
	specRoot *argparse.Parser
	specErr  error
)

// Root returns the hermes root parser built from the embedded spec.
func Root() (*argparse.Parser, error) {
	specOnce.Do(func() { specRoot, specErr = argparse.LoadSpec(specJSON) })
	return specRoot, specErr
}
