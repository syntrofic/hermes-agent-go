package proc

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// BuildOptions are build_subprocess_env's keyword arguments. The zero value is the official
// default (scrub_secrets=True, inherit_profile_home=True).
type BuildOptions struct {
	NoScrub       bool              // scrub_secrets=False: keep the base's secrets (git credential flows, bws/op)
	NoProfileHome bool              // inherit_profile_home=False (only read when NoScrub)
	Extra         map[string]string // applied last; _HERMES_FORCE_<NAME> unwraps to NAME when scrubbing
}

// BuildSubprocessEnv is terminal_backends.local.build_subprocess_env on DefaultHost.
// base nil snapshots the process environment.
func BuildSubprocessEnv(base map[string]string, o BuildOptions) map[string]string {
	return DefaultHost.BuildSubprocessEnv(base, o)
}

// ScrubEnv is _sanitize_subprocess_env: the scrubbing child-env factory used by background
// and PTY spawns, user-script runners, search workers and hook commands.
func ScrubEnv(base, extra map[string]string) map[string]string {
	return DefaultHost.ScrubEnv(base, extra)
}

// HermesSubprocessEnv is hermes_subprocess_env (non-terminal children: browser, TUI host,
// ACP agents). Tier 1 secrets always go; provider/tool credentials go unless inheritCredentials.
func HermesSubprocessEnv(base map[string]string, inheritCredentials bool) map[string]string {
	return DefaultHost.HermesSubprocessEnv(base, inheritCredentials)
}

func copyEnv(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// BuildSubprocessEnv: see the package-level function.
func (h Host) BuildSubprocessEnv(base map[string]string, o BuildOptions) map[string]string {
	var env map[string]string
	if base != nil {
		env = copyEnv(base)
	} else {
		env = h.Environ()
	}
	if !o.NoScrub {
		return h.ScrubEnv(env, o.Extra)
	}
	if !o.NoProfileHome {
		h.applyProfileHome(env)
	}
	for k, v := range o.Extra {
		env[k] = v
	}
	stripSupervisedProcessIdentity(env)
	return h.delegatedChildSubprocessEnv(env)
}

// ScrubEnv: see the package-level function.
func (h Host) ScrubEnv(base, extra map[string]string) map[string]string {
	out := map[string]string{}
	registered := h.registeredAdapterSecretEnv().union(h.homeDeclaredKeyEnv())
	h.filterSecretEnv(dropBridgeMarkers(copyEnv(base)), out, false, registered)
	if extra != nil {
		h.filterSecretEnv(dropBridgeMarkers(copyEnv(extra)), out, true, registered)
	}
	out["PATH"] = prependMissingPathEntries(out["PATH"], nonEmpty(h.HermesBinDir()))
	return h.finalizeChildEnv(out)
}

// HermesSubprocessEnv: see the package-level function.
func (h Host) HermesSubprocessEnv(base map[string]string, inheritCredentials bool) map[string]string {
	var env map[string]string
	if base != nil {
		env = copyEnv(base)
	} else {
		env = h.Environ()
	}
	h.scrubCredentials(env, inheritCredentials)
	if _, ok := env["PYTHONUTF8"]; !ok {
		env["PYTHONUTF8"] = "1"
	}
	return h.finalizeChildEnv(env)
}

func nonEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

// prependMissingPathEntries is _prepend_missing_path_entries.
func prependMissingPathEntries(existing string, dirs []string) string {
	var entries []string
	for _, e := range strings.Split(existing, string(os.PathListSeparator)) {
		if e != "" {
			entries = append(entries, e)
		}
	}
	var missing []string
	for _, d := range dirs {
		found := false
		for _, e := range entries {
			if e == d {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, d)
		}
	}
	if len(missing) == 0 {
		return existing
	}
	return strings.Join(append(missing, entries...), string(os.PathListSeparator))
}

// filterSecretEnv is _filter_secret_env (env_passthrough cannot re-allow a blocklisted name,
// so only the BUZZ_* first-party carve-out lets one through).
func (h Host) filterSecretEnv(items, out map[string]string, unwrapForce bool, registered nameSet) {
	for _, key := range sortedKeys(items) {
		value := items[key]
		if strings.HasPrefix(key, pol.ForcePrefix) {
			if !unwrapForce {
				continue
			}
			key = key[len(pol.ForcePrefix):]
			if !IsHermesInternalSecret(key) {
				out[key] = value
			}
			continue
		}
		if IsHermesInternalSecret(key) || pluginStripFolded.has(strings.ToUpper(key)) {
			continue
		}
		firstParty := h.isTerminalFirstPartyEnv(key)
		if h.isProviderEnvBlocklisted(key, registered) && !firstParty {
			continue
		}
		out[key] = value
	}
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// scrubCredentials is _scrub_credentials: Tier 1 always, Tier 2 unless inheritCredentials.
func (h Host) scrubCredentials(env map[string]string, inheritCredentials bool) {
	homeSecrets := h.homeAdapterSecretEnv()
	strip := alwaysStripFolded.union(pluginStripFolded).union(homeSecrets)
	registered := h.registryAdapterSecretEnv().union(h.homeDeclaredKeyEnv())
	dropBridgeMarkers(env)
	for _, key := range sortedKeys(env) {
		if strip.has(strings.ToUpper(key)) ||
			(!inheritCredentials && h.isProviderEnvBlocklisted(key, registered)) ||
			strings.HasPrefix(key, pol.ForcePrefix) || IsHermesInternalSecret(key) {
			delete(env, key)
		}
	}
}

// isProviderEnvBlocklisted is _is_provider_env_blocklisted: exact or case-folded membership
// in the provider/tool/adapter blocklist, or the per-profile registered names.
func (h Host) isProviderEnvBlocklisted(name string, registered nameSet) bool {
	upper := strings.ToUpper(name)
	bl := h.providerBlocklist()
	if bl.has(name) || bl.has(upper) {
		return true
	}
	return registered.has(upper)
}

// IsProviderEnvBlocklisted reports whether name is a Hermes-managed provider/tool credential
// or adapter secret for the current home (env_passthrough refuses such names).
func IsProviderEnvBlocklisted(name string) bool {
	h := DefaultHost
	return h.isProviderEnvBlocklisted(name, h.registeredAdapterSecretEnv().union(h.homeDeclaredKeyEnv()))
}

// providerBlocklist is _HERMES_PROVIDER_ENV_BLOCKLIST as the process computes it at import:
// the dumped static table plus the env names of the process home's user platform plugins that
// hermes_cli.config injects into OPTIONAL_ENV_VARS (category tool/messaging, or a password
// setting) when the name is not already declared.
func (h Host) providerBlocklist() nameSet {
	extra := nameSet{}
	for _, m := range h.userPlatformManifests() {
		for _, e := range manifestEnvEntries(m, true) {
			if optionalEnvVars.has(e.name) {
				continue
			}
			cat := e.category
			if cat == "" {
				cat = "messaging"
			}
			if cat == "tool" || cat == "messaging" || (cat == "setting" && e.secret) {
				extra[e.name] = struct{}{}
			}
		}
	}
	if len(extra) == 0 {
		return providerBlocklist
	}
	return providerBlocklist.union(extra)
}

func (h Host) isTerminalFirstPartyEnv(name string) bool {
	upper := strings.ToUpper(name)
	match := false
	for _, p := range pol.TerminalFirstPartyPrefixes {
		if strings.HasPrefix(upper, p) {
			match = true
		}
	}
	if !match {
		return false
	}
	if h.Getenv("BUZZ_MANAGED_AGENT") != "" {
		return true
	}
	return strings.ToLower(strings.TrimSpace(h.Getenv("HERMES_SESSION_PLATFORM"))) == "buzz"
}

// finalizeChildEnv is _finalize_child_env: profile home + scratch temp vars, Hermes runtime
// markers stripped, supervisor identity stripped, Kanban worker identity scrubbed.
func (h Host) finalizeChildEnv(env map[string]string) map[string]string {
	h.applyProfileHome(env)
	for _, m := range pol.ActiveVenvMarkers {
		delete(env, m)
	}
	stripSupervisedProcessIdentity(env)
	return h.delegatedChildSubprocessEnv(env)
}

func carryGatewayProfilePin(env map[string]string) {
	ext := strings.ToLower(strings.TrimSpace(env["HERMES_GATEWAY_EXTERNAL_SUPERVISOR"]))
	if env["HERMES_SUPERVISED_CHILD"] != "" || ext == "1" || ext == "true" || ext == "yes" || ext == "on" {
		env[pol.GatewayProfilePinEnv] = "1"
	}
}

func stripSupervisedProcessIdentity(env map[string]string) {
	carryGatewayProfilePin(env)
	for _, n := range pol.SupervisedIdentityVars {
		delete(env, n)
	}
}

// dropBridgeMarkers is gateway.bridged_env.drop_bridge_markers.
func dropBridgeMarkers(env map[string]string) map[string]string {
	var markers []string
	for k := range env {
		if strings.HasPrefix(strings.ToUpper(k), pol.BridgedMarkerPrefix) {
			markers = append(markers, k)
		}
	}
	for _, k := range markers {
		name := k[len(pol.BridgedMarkerPrefix):]
		if v, ok := env[name]; name != "" && ok && bridgedDigest(v) == env[k] {
			delete(env, name)
		}
	}
	for _, k := range markers {
		delete(env, k)
	}
	return env
}

func (h Host) delegatedChildSubprocessEnv(env map[string]string) map[string]string {
	m := pol.DelegatedChildEnvMarker
	if h.Getenv(m) == "" && h.Getenv("HERMES_KANBAN_TASK") == "" && env["HERMES_KANBAN_TASK"] == "" && env[m] == "" {
		return env
	}
	out := map[string]string{}
	for k, v := range env {
		if !kanbanEnvKeys.has(k) {
			out[k] = v
		}
	}
	if out["HERMES_SESSION_SOURCE"] == "kanban" {
		delete(out, "HERMES_SESSION_SOURCE")
	}
	if inh := env[m]; inh != "" && inh != "1" {
		out[m] = inh
	} else if kh := h.KanbanHome(); kh != "" {
		out[m] = kh
	} else {
		out[m] = "1"
	}
	return out
}

// ---- HOME contract (hermes_constants.apply_subprocess_home_env) ----

func (h Host) envGet(env map[string]string, key string) string {
	v := env[key]
	if v == "" {
		v = h.Getenv(key)
	}
	return strings.TrimSpace(v)
}

func (h Host) profileHomePath(env map[string]string) string {
	hh := env["HERMES_HOME"]
	if hh == "" {
		hh = h.Getenv("HERMES_HOME")
	}
	if hh == "" {
		return ""
	}
	p := filepath.Join(expandHermesHome(hh, h.Getenv), "home")
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return p
	}
	return ""
}

func (h Host) normHomePath(p string) string {
	raw := strings.TrimSpace(p)
	if raw == "" {
		return ""
	}
	abs, err := filepath.Abs(expandUser(raw, h.Getenv))
	if err != nil {
		return raw
	}
	return abs
}

func (h Host) isProfileHome(candidate, profileHome string) bool {
	return candidate != "" && profileHome != "" && h.normHomePath(candidate) == h.normHomePath(profileHome)
}

// realHome is get_real_home: the OS user's home, never the profile HOME.
func (h Host) realHome(env map[string]string) string {
	profileHome := h.profileHomePath(env)
	cands := []string{h.envGet(env, "HERMES_REAL_HOME"), h.envGet(env, "HOME"), h.PasswdHome(), h.envGet(env, "USERPROFILE")}
	if d, p := h.envGet(env, "HOMEDRIVE"), h.envGet(env, "HOMEPATH"); d != "" && p != "" {
		if strings.HasPrefix(p, "\\") || strings.HasPrefix(p, "/") {
			cands = append(cands, d+p)
		} else {
			cands = append(cands, filepath.Join(d, p))
		}
	}
	if e := expandUser("~", h.Getenv); e != "~" {
		cands = append(cands, e)
	}
	seen := map[string]bool{}
	for _, c := range cands {
		if c == "" {
			continue
		}
		k := h.normHomePath(c)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		if !h.isProfileHome(c, profileHome) {
			return c
		}
	}
	if t := h.TempDir(); t != "" {
		return t
	}
	return "/tmp"
}

var homeModeAliases = map[string]string{"isolated": "profile", "profile_home": "profile", "profile-home": "profile",
	"host": "real", "user": "real", "real_home": "real", "real-home": "real"}

// subprocessHome is get_subprocess_home ("" = leave HOME alone).
func (h Host) subprocessHome(env map[string]string) string {
	profileHome := h.profileHomePath(env)
	v := env["TERMINAL_HOME_MODE"]
	if v == "" {
		v = h.Getenv("TERMINAL_HOME_MODE")
	}
	if v == "" {
		v = "auto"
	}
	mode := strings.ToLower(strings.TrimSpace(v))
	if mode == "" {
		mode = "auto"
	}
	if a, ok := homeModeAliases[mode]; ok {
		mode = a
	}
	if mode == "profile" {
		return profileHome
	}
	real := h.realHome(env)
	current := h.envGet(env, "HOME")
	repaired := ""
	if h.normHomePath(real) != h.normHomePath(current) {
		repaired = real
	}
	if mode == "real" {
		return repaired
	}
	if profileHome != "" && h.IsContainer() {
		return profileHome
	}
	if current == "" || h.isProfileHome(current, profileHome) {
		return repaired
	}
	return ""
}

func (h Host) applyProfileHome(env map[string]string) {
	if r := h.realHome(env); r != "" {
		env["HERMES_REAL_HOME"] = r
	}
	if hm := h.subprocessHome(env); hm != "" {
		env["HOME"] = hm
	}
	h.applyScratchTmpEnv(env)
}

// ScratchTmpEnvVars are the temp vars Hermes points at <HERMES_HOME>/cache/scratch.
var ScratchTmpEnvVars = []string{"TMPDIR", "TMP", "TEMP"}

const scratchDirMarkerEnv = "HERMES_SCRATCH_DIR"

// applyScratchTmpEnv is apply_scratch_tmp_env: a temp var the user set wins; one Hermes set
// earlier (equal to HERMES_SCRATCH_DIR) is re-derived for this env's home.
func (h Host) applyScratchTmpEnv(env map[string]string) bool {
	ours := env[scratchDirMarkerEnv]
	for _, k := range ScratchTmpEnvVars {
		if v := strings.TrimSpace(env[k]); v != "" && v != ours {
			return false
		}
	}
	hh := strings.TrimSpace(env["HERMES_HOME"])
	var base string
	if hh != "" {
		base = expandHermesHome(hh, h.Getenv)
	} else if p := strings.TrimSpace(h.Getenv("HERMES_HOME")); p != "" {
		base = expandHermesHome(p, h.Getenv)
	} else {
		base = filepath.Join(expandUser("~", h.Getenv), ".hermes")
	}
	scratch := ScratchDir(base)
	for _, k := range ScratchTmpEnvVars {
		env[k] = scratch
	}
	env[scratchDirMarkerEnv] = scratch
	return true
}

// ScratchDir is get_scratch_dir(prune=False): <home>/cache/scratch, created owner-only
// (a managed/shared home keeps its own mode policy).
func ScratchDir(hermesHome string) string {
	s := filepath.Join(hermesHome, "cache", "scratch")
	if err := os.MkdirAll(s, 0o700); err == nil && !home.Managed(hermesHome) && !home.ChmodSkipped() {
		_ = os.Chmod(s, 0o700)
	}
	return s
}

// ---- per-home declared names ----

func (h Host) processHermesHome() string {
	if p := strings.TrimSpace(h.Getenv("HERMES_HOME")); p != "" {
		return expandHermesHome(p, h.Getenv)
	}
	return filepath.Join(expandUser("~", h.Getenv), ".hermes")
}

type manifestEnv struct {
	name     string
	secret   bool
	category string
}

// manifestEnvEntries is hermes_cli.config._platform_manifest_env_entries.
func manifestEnvEntries(m map[string]any, optional bool) []manifestEnv {
	var list []any
	if r, ok := m["requires_env"].([]any); ok {
		list = append(list, r...)
	}
	if optional {
		if r, ok := m["optional_env"].([]any); ok {
			list = append(list, r...)
		}
	}
	var out []manifestEnv
	for _, e := range list {
		meta := map[string]any{}
		switch t := e.(type) {
		case string:
			meta["name"] = t
		case map[string]any:
			meta = t
		}
		name, _ := meta["name"].(string)
		if name == "" {
			continue
		}
		secret := truthy(meta["password"]) || truthy(meta["secret"])
		if pw, ok := meta["password"].(bool); !secret && !(ok && !pw) {
			secret = hasSecretSuffix(strings.ToUpper(name))
		}
		cat, _ := meta["category"].(string)
		out = append(out, manifestEnv{name: name, secret: secret, category: cat})
	}
	return out
}

func truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case int:
		return t != 0
	case float64:
		return t != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

// userPlatformManifests reads <home>/plugins/platforms/*/plugin.y{a,}ml and flat
// <home>/plugins/*/plugin.y{a,}ml declaring kind: platform (_platform_manifest_paths, "user").
func (h Host) userPlatformManifests() []map[string]any {
	root := filepath.Join(h.processHermesHome(), "plugins")
	var out []map[string]any
	for _, r := range []struct {
		dir         string
		requireKind bool
	}{{filepath.Join(root, "platforms"), false}, {root, true}} {
		ents, err := os.ReadDir(r.dir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			n := e.Name()
			if strings.HasPrefix(n, "__") && strings.HasSuffix(n, "__") {
				continue
			}
			st, err := os.Stat(filepath.Join(r.dir, n))
			if err != nil || !st.IsDir() {
				continue
			}
			for _, fn := range []string{"plugin.yaml", "plugin.yml"} {
				p := filepath.Join(r.dir, n, fn)
				fst, err := os.Stat(p)
				if err != nil || !fst.Mode().IsRegular() {
					continue
				}
				b, err := os.ReadFile(p)
				if err != nil {
					continue
				}
				b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
				var m map[string]any
				if yaml.Unmarshal(b, &m) != nil || m == nil {
					continue
				}
				if r.requireKind && m["kind"] != "platform" {
					continue
				}
				out = append(out, m)
			}
		}
	}
	return out
}

// homeAdapterSecretEnv is _home_adapter_secret_env: secret messaging names the process home's
// user platform plugins declare, minus core-declared and process-wide adapter secrets.
func (h Host) homeAdapterSecretEnv() nameSet {
	out := nameSet{}
	for _, m := range h.userPlatformManifests() {
		for _, e := range manifestEnvEntries(m, true) {
			cat := e.category
			if cat == "" {
				cat = "messaging"
			}
			u := strings.ToUpper(e.name)
			if e.secret && cat == "messaging" && !coreDeclaredUpper.has(u) && !adapterSecretEnv.has(u) {
				out[u] = struct{}{}
			}
		}
	}
	return out
}

// registryAdapterSecretEnv is _registry_adapter_secret_env: secret-named required_env of the
// gateway's registered platform adapters. A CLI/agent process registers only the bundled
// adapters, whose secrets are already in the dumped adapter table, plus the home's user
// platform plugins, which homeAdapterSecretEnv covers.
func (h Host) registryAdapterSecretEnv() nameSet { return nameSet{} }

func (h Host) registeredAdapterSecretEnv() nameSet {
	return h.registryAdapterSecretEnv().union(h.homeAdapterSecretEnv())
}

var (
	keyEnvFieldRE     = regexp.MustCompile(`(?i)(?:^|_)(?:key|token|secret|password)_env$`)
	credentialFieldRE = regexp.MustCompile(`(?i)(?:^|_)(?:key|token|secret|password)$`)
	envRefRE          = regexp.MustCompile(`\$\{([^}]+)\}`)
	nonEnvSecretRefRE = regexp.MustCompile(`^[a-z][a-z0-9_-]*:`)
)

// snakeField folds camelCase to snake_case (re.sub(r"(?<=[a-z0-9])(?=[A-Z])", "_", key)).
func snakeField(k string) string {
	var b strings.Builder
	for i := 0; i < len(k); i++ {
		c := k[i]
		if i > 0 && c >= 'A' && c <= 'Z' {
			p := k[i-1]
			if p >= 'a' && p <= 'z' || p >= '0' && p <= '9' {
				b.WriteByte('_')
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

func keyString(k any) string {
	switch t := k.(type) {
	case string:
		return t
	case bool:
		if t {
			return "True"
		}
		return "False"
	case nil:
		return "None"
	}
	b, _ := yaml.Marshal(k)
	return strings.TrimSpace(string(b))
}

func declaredKeyEnvs(node any, out nameSet) {
	switch t := node.(type) {
	case []any:
		for _, it := range t {
			declaredKeyEnvs(it, out)
		}
	case map[string]any:
		for k, v := range t {
			if s, ok := v.(string); ok && keyEnvFieldRE.MatchString(snakeField(k)) {
				if n := strings.TrimSpace(s); n != "" {
					out[n] = struct{}{}
				}
			}
			declaredKeyEnvs(v, out)
		}
	}
}

func envRefVarName(ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "env:") {
		return strings.TrimSpace(ref[4:])
	}
	if strings.Contains(ref, ":") && nonEnvSecretRefRE.MatchString(ref) {
		return ""
	}
	return ref
}

func refNames(v string, out nameSet) {
	for _, m := range envRefRE.FindAllStringSubmatch(v, -1) {
		if n := envRefVarName(m[1]); n != "" {
			out[n] = struct{}{}
		}
	}
}

func credentialEnvRefs(node any, out nameSet) {
	switch t := node.(type) {
	case []any:
		for _, it := range t {
			credentialEnvRefs(it, out)
		}
	case map[string]any:
		for k, v := range t {
			if s, ok := v.(string); ok && credentialFieldRE.MatchString(snakeField(k)) {
				refNames(s, out)
			} else {
				credentialEnvRefs(v, out)
			}
		}
	}
}

// normalizeYAML turns yaml.v3 map[any]any-free output into map[string]any with str() keys.
func normalizeYAML(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[k] = normalizeYAML(x)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, x := range t {
			out[keyString(k)] = normalizeYAML(x)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, x := range t {
			out[i] = normalizeYAML(x)
		}
		return out
	}
	return v
}

// homeDeclaredKeyEnv is _home_declared_key_env: env names the process home's raw config.yaml
// points a credential at (key_env-style pointer fields, expanded ${VAR} pointers, and ${VAR}
// refs inside credential fields), mcp_servers skipped, upper-folded.
func (h Host) homeDeclaredKeyEnv() nameSet {
	b, err := os.ReadFile(filepath.Join(h.processHermesHome(), "config.yaml"))
	if err != nil {
		return nameSet{}
	}
	var raw any
	if yaml.Unmarshal(b, &raw) != nil {
		return nameSet{}
	}
	root, ok := normalizeYAML(raw).(map[string]any)
	if !ok {
		return nameSet{}
	}
	src := map[string]any{}
	for k, v := range root {
		if k != "mcp_servers" {
			src[k] = v
		}
	}
	pointers := nameSet{}
	declaredKeyEnvs(src, pointers)
	refs := nameSet{}
	credentialEnvRefs(src, refs)
	if model, ok := root["model"].(map[string]any); ok {
		if api, ok := model["api"].(string); ok {
			refNames(api, refs)
		}
	}
	out := nameSet{}
	for n := range pointers {
		out[strings.ToUpper(n)] = struct{}{}
		if strings.Contains(n, "${") {
			e := strings.TrimSpace(expandEnvRefs(n, h.Getenv))
			if e != "" && !strings.Contains(e, "${") {
				out[strings.ToUpper(e)] = struct{}{}
			}
		}
	}
	for n := range refs {
		out[strings.ToUpper(n)] = struct{}{}
	}
	return out
}

// expandEnvRefs is hermes_cli.config._expand_env_vars for one string: ${VAR}/${env:VAR} with a
// set value are replaced, unresolved refs stay verbatim.
func expandEnvRefs(s string, getenv func(string) string) string {
	return envRefRE.ReplaceAllStringFunc(s, func(m string) string {
		n := envRefVarName(m[2 : len(m)-1])
		if n == "" {
			return m
		}
		if v := getenv(n); v != "" {
			return v
		}
		return m
	})
}
