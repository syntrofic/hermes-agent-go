package plugins

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Exit codes of EnsureDefaults: official hermes_cli.default_plugins_ensure.ENSURE_EXIT_*.
const (
	EnsureExitOK      = 0 // nothing pending, installed, or only platform defaults left to the background installer
	EnsureExitOwed    = 2 // offline / failed / unreadable home: retried on the next start
	EnsureExitTimeout = 3 // hard deadline hit: the background installer keeps going
	EnsureExitSkipped = 4 // the fetch policy denied every target home
)

// ProfileCreateEnsureTimeout is official PROFILE_CREATE_ENSURE_TIMEOUT (120 s): the bound
// `hermes profile create` gives the default-plugin pass.
const ProfileCreateEnsureTimeout = 120 * time.Second

// EnsureOptions are the arguments of official ensure_defaults(*, timeout, homes, say).
type EnsureOptions struct {
	// Homes are the HERMES_HOME directories to provision. Empty means every dependency home
	// (official pm.plugins_state.dependency_homes); `profile create` passes only the new profile.
	Homes []string
	// Timeout bounds the whole foreground pass (catalog fetch + installs). Zero means
	// ProfileCreateEnsureTimeout.
	Timeout time.Duration
	// Say receives progress lines (official say=logger.info for profile create). Nil discards them.
	Say func(string)
}

// EnsurePayload is official _ensure_payload's dict.
type EnsurePayload struct {
	State         string   `json:"state"` // nothing-pending | installed | background | owed | timeout | skipped
	PendingBefore []string `json:"pending_before"`
	Installed     []string `json:"installed"`
	Owed          []string `json:"owed"`
	Background    []string `json:"background,omitempty"`
	ElapsedS      float64  `json:"elapsed_s"`
}

// EnsureDefaults is the Go entry point for official default_plugins.ensure_defaults, the
// "default plugin install" step lane 00's `hermes profile create` calls for a fresh profile:
//
//	code, payload := plugins.EnsureDefaults(ctx, plugins.EnsureOptions{
//		Homes: []string{profileHome}, Timeout: plugins.ProfileCreateEnsureTimeout, Say: logf})
//	switch code {
//	case plugins.EnsureExitTimeout: warn("default plugins: timed out after 120s; continuing in background")
//	case plugins.EnsureExitOwed:    warn("default plugins: could not install (" + strings.Join(payload.Owed, ", ") + "); will retry on next start")
//	}
//
// Contract (kept stable for callers): it never returns an error and never panics; every
// failure is a code plus payload. It installs each catalog entry marked default (tier official
// or verified, runnable on this OS and Hermes version) that the home has not settled yet (not
// installed, not explicitly disabled, not recorded by an earlier pass), with the same layout
// as `hermes plugins install <name>`: the tree at <home>/plugins/<dir>, its record in
// <home>/plugins/.install-metadata.json, and the installer's marker. ctx cancellation counts
// as the deadline (EnsureExitTimeout).
//
// Until the plugin installer lands in this package (lane 04's install/update PR), every pending
// default is reported as owed (EnsureExitOwed) and nothing is written; callers surface that as
// the official retry warning, never as success.
func EnsureDefaults(ctx context.Context, opts EnsureOptions) (int, EnsurePayload) {
	start := time.Now()
	if opts.Timeout <= 0 {
		opts.Timeout = ProfileCreateEnsureTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	var pending []string
	for _, e := range LoadCatalog() {
		if !e.Default || (e.Tier != "official" && e.Tier != "verified") {
			continue
		}
		for _, h := range opts.Homes {
			if sel, err := ReadSelection(h); err == nil {
				if _, off := sel.Disabled[e.Name]; off {
					continue // the user explicitly disabled it: settled
				}
			}
			if _, err := os.Stat(filepath.Join(UserPluginsDir(h), e.Name)); err != nil {
				pending = append(pending, e.Name)
				break
			}
		}
	}
	sort.Strings(pending)
	p := EnsurePayload{PendingBefore: pending, Installed: []string{}, Owed: []string{}}
	p.ElapsedS = time.Since(start).Seconds()
	if ctx.Err() != nil {
		p.State = "timeout"
		return EnsureExitTimeout, p
	}
	if len(pending) == 0 {
		p.State = "nothing-pending"
		return EnsureExitOK, p
	}
	p.State, p.Owed = "owed", append([]string(nil), pending...)
	if opts.Say != nil {
		opts.Say("default plugins owed: " + joinComma(pending))
	}
	return EnsureExitOwed, p
}

func joinComma(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
