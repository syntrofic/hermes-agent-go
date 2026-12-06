package plugins

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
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

// InstallIdentifier is official PluginCatalogEntry.install_identifier: repo#subdir for
// monorepo entries, else repo. Empty when Repo is empty (bare catalog name still needs
// live catalog resolve — EnsureDefaults owes those).
func (e CatalogEntry) InstallIdentifier() string {
	repo := strings.TrimSpace(e.Repo)
	if repo == "" {
		return ""
	}
	if sub := strings.Trim(strings.TrimSpace(e.Subdir), "/"); sub != "" {
		return repo + "#" + sub
	}
	return repo
}

// FetchPolicy is official default_plugins.fetch_policy: "allowed" | "denied" | "unreadable".
func FetchPolicy(home string) string {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_DISABLE_LAZY_INSTALLS")))
	if v == "1" || v == "true" || v == "yes" {
		return "denied"
	}
	user, err := config.LoadUser(filepath.Join(home, "config.yaml"))
	if err != nil {
		return "unreadable"
	}
	allowed := true
	if sec, ok := user.M["security"].(*pyval.Map); ok {
		if raw, ok := sec.M["allow_lazy_installs"]; ok && raw != nil {
			switch t := raw.(type) {
			case bool:
				allowed = t
			case string:
				s := strings.TrimSpace(strings.ToLower(t))
				allowed = !(s == "false" || s == "0" || s == "no")
			default:
				allowed = false
			}
		}
	}
	if allowed {
		return "allowed"
	}
	return "denied"
}

// EnsureDefaults is the Go entry point for official default_plugins.ensure_defaults, the
// "default plugin install" step lane 00's `hermes profile create` calls for a fresh profile:
//
//	code, payload := plugins.EnsureDefaults(ctx, plugins.EnsureOptions{
//		Homes: []string{profileHome}, Timeout: plugins.ProfileCreateEnsureTimeout, Say: logf})
//
// Contract: never returns an error and never panics; every failure is a code plus payload.
// Catalog entries marked default (official/verified, runnable on this OS and Hermes version)
// that the home has not settled yet are installed via InstallFromGit using the entry's
// InstallIdentifier (repo[#subdir]) and SHA pin. Bare catalog names without a repo, or
// installs that fail (offline / refuse), stay owed (EnsureExitOwed) for the next start.
// ctx cancellation counts as the deadline (EnsureExitTimeout).
func EnsureDefaults(ctx context.Context, opts EnsureOptions) (int, EnsurePayload) {
	start := time.Now()
	if opts.Timeout <= 0 {
		opts.Timeout = ProfileCreateEnsureTimeout
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	entries := defaultCatalogEntries()
	homes := opts.Homes
	p := EnsurePayload{Installed: []string{}, Owed: []string{}}

	if len(homes) == 0 {
		p.State = "nothing-pending"
		p.ElapsedS = time.Since(start).Seconds()
		return EnsureExitOK, p
	}

	policies := map[string]string{}
	var allowed, unreadable []string
	deniedAll := true
	for _, h := range homes {
		pol := FetchPolicy(h)
		policies[h] = pol
		switch pol {
		case "allowed":
			allowed = append(allowed, h)
			deniedAll = false
		case "unreadable":
			unreadable = append(unreadable, h)
			deniedAll = false
			p.Owed = append(p.Owed, h)
		case "denied":
			// skip this home
		default:
			deniedAll = false
		}
	}
	if deniedAll && len(homes) > 0 {
		p.State = "skipped"
		p.ElapsedS = time.Since(start).Seconds()
		return EnsureExitSkipped, p
	}

	type pending struct {
		home  string
		entry CatalogEntry
	}
	var work []pending
	pendingNames := map[string]struct{}{}
	for _, e := range entries {
		for _, h := range allowed {
			if sel, err := ReadSelection(h); err == nil {
				if _, off := sel.Disabled[e.Name]; off {
					continue
				}
			}
			if settledDefault(h, e.Name) {
				continue
			}
			work = append(work, pending{home: h, entry: e})
			pendingNames[e.Name] = struct{}{}
		}
	}
	p.PendingBefore = sortedNameSet(pendingNames)
	if ctx.Err() != nil {
		p.State = "timeout"
		p.Owed = append([]string(nil), p.PendingBefore...)
		p.ElapsedS = time.Since(start).Seconds()
		return EnsureExitTimeout, p
	}
	if len(work) == 0 && len(p.Owed) == 0 {
		p.State = "nothing-pending"
		p.ElapsedS = time.Since(start).Seconds()
		return EnsureExitOK, p
	}

	installedSet := map[string]struct{}{}
	owedSet := map[string]struct{}{}
	for _, n := range p.Owed {
		owedSet[n] = struct{}{}
	}

	for i, w := range work {
		if ctx.Err() != nil {
			for _, left := range work[i:] {
				owedSet[left.entry.Name] = struct{}{}
			}
			p.State = "timeout"
			p.Installed = sortedNameSet(installedSet)
			p.Owed = sortedNameSet(owedSet)
			p.ElapsedS = time.Since(start).Seconds()
			return EnsureExitTimeout, p
		}
		id := w.entry.InstallIdentifier()
		if id == "" || LooksLikeCatalogName(id) {
			// Live catalog resolve for bare names is not wired yet — owe this entry.
			owedSet[w.entry.Name] = struct{}{}
			if opts.Say != nil {
				opts.Say("default plugin owed (no git identifier): " + w.entry.Name)
			}
			continue
		}
		enable := true
		_, err := InstallFromGit(ctx, w.home, id, InstallOptions{
			Ref:     strings.TrimSpace(w.entry.SHA),
			Enable:  &enable,
			YesDeps: true,
		})
		if err != nil {
			owedSet[w.entry.Name] = struct{}{}
			if opts.Say != nil {
				opts.Say("default plugin owed: " + w.entry.Name + " (" + err.Error() + ")")
			}
			continue
		}
		installedSet[w.entry.Name] = struct{}{}
		delete(owedSet, w.entry.Name)
		if opts.Say != nil {
			opts.Say("installed default plugin: " + w.entry.Name)
		}
	}

	p.Installed = sortedNameSet(installedSet)
	p.Owed = sortedNameSet(owedSet)
	p.ElapsedS = time.Since(start).Seconds()
	switch {
	case len(p.Owed) > 0:
		p.State = "owed"
		return EnsureExitOwed, p
	case len(p.Installed) > 0:
		p.State = "installed"
		return EnsureExitOK, p
	default:
		p.State = "nothing-pending"
		return EnsureExitOK, p
	}
}

// testDefaultEntries, when non-nil (tests only), replaces LoadCatalog filtering so
// local file:// fixtures can exercise the installer path without relaxing catalog
// admission (which requires https:// repos).
var testDefaultEntries []CatalogEntry

func defaultCatalogEntries() []CatalogEntry {
	if testDefaultEntries != nil {
		return append([]CatalogEntry(nil), testDefaultEntries...)
	}
	var out []CatalogEntry
	for _, e := range LoadCatalog() {
		if !e.Default || (e.Tier != "official" && e.Tier != "verified") {
			continue
		}
		if CatalogPlatformError(e) != "" || CatalogHermesError(e) != "" {
			continue
		}
		if coreStillShipsPlatform(e) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func coreStillShipsPlatform(e CatalogEntry) bool {
	if e.Category != "platform" {
		return false
	}
	root := BundledPluginsDir()
	if root == "" {
		return false
	}
	st, err := os.Stat(filepath.Join(root, "platforms", e.Name, "__init__.py"))
	return err == nil && st.Mode().IsRegular()
}

// settledDefault is true when the plugin tree already exists under the home
// (official _settled's "tree on disk and not unfinished" fast path for EnsureDefaults).
func settledDefault(home, name string) bool {
	st, err := os.Stat(filepath.Join(UserPluginsDir(home), name))
	return err == nil && st.IsDir()
}

func sortedNameSet(m map[string]struct{}) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

