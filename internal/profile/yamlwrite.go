package profile

import (
	"os"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// atomicReplaceYAML is official atomic_config_replace: write stripped mapping over the file.
func atomicReplaceYAML(path string, state *pyval.Map) error {
	perm := os.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		perm = st.Mode().Perm()
	}
	src, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	out, err := config.RoundTripMerge(src, state)
	if err != nil {
		return err
	}
	if err := config.WriteUserConfig(path, out); err != nil {
		return err
	}
	return os.Chmod(path, perm)
}

// atomicWriteYAMLFresh writes a new config from a mapping (seed).
func atomicWriteYAMLFresh(path string, state *pyval.Map) error {
	out, err := config.RoundTripMerge(nil, state)
	if err != nil {
		return err
	}
	if err := config.WriteUserConfig(path, out); err != nil {
		return err
	}
	// Fresh seed configs are owner-only (oracle fresh_defaults mode 0o600).
	return os.Chmod(path, 0o600)
}
