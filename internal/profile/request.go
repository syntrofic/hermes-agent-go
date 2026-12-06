// Package profile is the shared create/provision path for `hermes profile create`
// and TUI gateway `profiles.create` (official hermes_cli.profiles.create_profile +
// hermes_cli.profile_provision.provision_profile). Lane 08 wires the RPC on top.
package profile

import (
	"context"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

// RPC codes for profiles.create (tui_gateway/methods_profiles.py).
const (
	CodeEmptyName   = 4061 // name required / empty
	CodeRefusal     = 4062 // CREATE_REFUSALS: ValueError / FileExistsError / FileNotFoundError
	CodePostFailure = 5062 // unexpected failure after/during create
)
// Request is official ProfileCreateRequest.
type Request struct {
	Name               string
	CloneFrom          *string // nil: not set; non-nil empty string is refused
	CloneAll           bool
	CloneConfig        bool // --clone or --clone-from without --clone-all
	CloneChannels      bool
	NoSkills           bool
	SyncImports        bool
	Description        string
	Soul               string // optional override; empty means default/seed
	Alias              bool   // write ~/.local/bin wrapper when free
	Quiet              bool   // bundled-skill seeding prints when false
	MirrorCredentials  bool   // launch keys / model (and auth unless shared)
	ShareAuth          bool   // read root auth.json instead of copying
	Model, Provider    string // explicit pin (dashboard); empty = inherit when mirroring
	KeepSkills         []string
}

// Fresh reports whether the new profile gets bundled skills instead of a source copy.
func (r Request) Fresh() bool {
	return r.CloneFrom == nil && !r.CloneAll && !r.CloneConfig
}

// Result is official ProvisionResult.
type Result struct {
	Path            string
	SkillsSeeded    map[string]any // seed_profile_skills result; nil when skipped/failed
	AliasPath       string
	AliasCollision  string
	Mirrored        map[string]any // env/auth/model_inherited/voice; auth may be "shared"
	ModelSet        bool
	ModelError      string
	MCPWritten      int
	SkillsDisabled  int
	Warnings        []string
}

// Receipt is official ProfileCreateReceipt — what the CLI prints / the gateway returns.
type Receipt struct {
	Path                string         `json:"path"`
	DisplayPath         string         `json:"display_path"`
	LaunchLabel         string         `json:"launch_label"`
	SourceLabel         string         `json:"source_label"`
	SkillsSynced        *int           `json:"skills_synced"` // nil: not seeded
	SkillsOptedOut      bool           `json:"skills_opted_out"`
	AliasPath           *string        `json:"alias_path"`
	AliasCollision      *string        `json:"alias_collision"`
	Mirrored            map[string]any `json:"mirrored"`
	Warnings            []string       `json:"warnings"`
	ClonedPlugins       []string       `json:"cloned_plugins"`
	MemoryProvider      *string        `json:"memory_provider"`
	ChannelsLeftBehind  []string       `json:"channels_left_behind"`
	SharedChannels      []string       `json:"shared_channels"`
	ServedNow           *bool          `json:"served_now"`
}

// EnsureOptions mirrors plugins.EnsureOptions. Profile create calls EnsureDefaultsFn.
type EnsureOptions struct {
	Homes   []string
	Timeout time.Duration
	Say     func(string)
}

// EnsurePayload mirrors plugins.EnsurePayload.
type EnsurePayload struct {
	State         string
	PendingBefore []string
	Installed     []string
	Owed          []string
	Background    []string
	ElapsedS      float64
}

// Exit codes of EnsureDefaults (official ENSURE_EXIT_*).
const (
	EnsureExitOK      = plugins.EnsureExitOK
	EnsureExitOwed    = plugins.EnsureExitOwed
	EnsureExitTimeout = plugins.EnsureExitTimeout
	EnsureExitSkipped = plugins.EnsureExitSkipped
)

// ProfileCreateEnsureTimeout is official PROFILE_CREATE_ENSURE_TIMEOUT.
const ProfileCreateEnsureTimeout = plugins.ProfileCreateEnsureTimeout

// EnsureDefaultsFn is the default-plugin hook, bound to plugins.EnsureDefaults (PR #21).
// Failed / bare-name defaults stay owed (exit 2); successful InstallFromGit returns installed.
var EnsureDefaultsFn = ensureDefaultsViaPlugins

func ensureDefaultsViaPlugins(ctx context.Context, opts EnsureOptions) (int, EnsurePayload) {
	code, p := plugins.EnsureDefaults(ctx, plugins.EnsureOptions{
		Homes: opts.Homes, Timeout: opts.Timeout, Say: opts.Say,
	})
	return code, EnsurePayload{
		State: p.State, PendingBefore: p.PendingBefore, Installed: p.Installed,
		Owed: p.Owed, Background: p.Background, ElapsedS: p.ElapsedS,
	}
}
