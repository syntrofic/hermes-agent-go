// Package profile is the shared create/provision path for `hermes profile create`
// and TUI gateway `profiles.create` (official hermes_cli.profiles.create_profile +
// hermes_cli.profile_provision.provision_profile). Lane 08 wires the RPC on top.
package profile

import (
	"context"
	"os"
	"strings"
	"time"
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

// EnsureOptions mirrors plugins.EnsureOptions (PR #21). Profile create calls EnsureDefaultsFn.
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
	EnsureExitOK      = 0
	EnsureExitOwed    = 2
	EnsureExitTimeout = 3
	EnsureExitSkipped = 4
)

// ProfileCreateEnsureTimeout is official PROFILE_CREATE_ENSURE_TIMEOUT.
const ProfileCreateEnsureTimeout = 120 * time.Second

// EnsureDefaultsFn is the default-plugin hook. Wired to plugins.EnsureDefaults once PR #21
// merges; until then the stub never claims a successful install (pending → owed).
var EnsureDefaultsFn = ensureDefaultsStub

func ensureDefaultsStub(ctx context.Context, opts EnsureOptions) (int, EnsurePayload) {
	// Stand-in for plugins.EnsureDefaults until PR #21 merges. Empty catalog → nothing-pending (OK),
	// matching oracle goldens. If a catalog is forced via HERMES_PLUGIN_CATALOG, return owed=2 —
	// never pretend the installer succeeded while it is not ported.
	start := time.Now()
	if opts.Timeout <= 0 {
		opts.Timeout = ProfileCreateEnsureTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	p := EnsurePayload{PendingBefore: []string{}, Installed: []string{}, Owed: []string{}}
	p.ElapsedS = time.Since(start).Seconds()
	if ctx.Err() != nil {
		p.State = "timeout"
		return EnsureExitTimeout, p
	}
	if strings.TrimSpace(os.Getenv("HERMES_PLUGIN_CATALOG")) != "" {
		p.Owed = []string{"default-plugins"}
		p.State = "owed"
		return EnsureExitOwed, p
	}
	p.State = "nothing-pending"
	return EnsureExitOK, p
}
