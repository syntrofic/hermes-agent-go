package config

import (
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// WriteConfigKeys is official hermes_cli.config_backend.write_config_keys for the file backend
// (v0.23.6): each edit sets (or, with Delete, removes) one dotted key in the raw user document,
// then the ruamel round-trip dump lands with drop_other_access (the file keeps its mode minus the
// "other" bits; a new file is 0644 → 0640). Unlike SaveConfig there is no default stripping and no
// _config_version stamp: only the named keys change. Callers: `hermes plugins auto-update`, and any
// command whose official code path calls write_config_key(s).
func WriteConfigKeys(path string, edits ...KV) error {
	src, err := readFileOrEmpty(path)
	if err != nil {
		return err
	}
	user, err := LoadUser(path)
	if err != nil {
		return err
	}
	if user == nil {
		user = pyval.NewMap()
	}
	for _, e := range edits {
		if e.Delete {
			UnsetNested(user, e.Key)
			continue
		}
		if err := SetNested(user, e.Key, e.Value); err != nil {
			return err
		}
	}
	return writeConfigUpdate(path, src, user)
}
