package cli

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// Official hermes_cli/profile_cmd.py (status, list, use, show) over hermes_cli/profiles.py.
func init() {
	Register("profile", withStartupHome(cmdProfileStatus))
	Register("profile list", withStartupHome(cmdProfileList))
	Register("profile use", withStartupHome(cmdProfileUse))
	Register("profile show", withStartupHome(cmdProfileShow))
	Register("profile alias", withStartupHome(cmdProfileAlias))
	Register("profile info", withStartupHome(cmdProfileInfo))
}

// withStartupHome runs official startup's ensure_hermes_home for the active home first
// (every official invocation seeds the skeleton and SOUL.md before dispatch).
func withStartupHome(h func(*Ctx) int) func(*Ctx) int {
	return func(c *Ctx) int {
		_ = home.EnsureSkeleton()
		return h(c)
	}
}

//go:embed data/profile_channels.json
var profileChannelsJSON []byte

var profileChannels struct {
	CredentialEnvKeys   map[string]string `json:"credential_env_keys"`
	NonExclusive        []string          `json:"non_exclusive"`
	ReservedNames       []string          `json:"reserved_names"`
	HermesSubcommands   []string          `json:"hermes_subcommands"`
	MemoryProviderNames []string          `json:"memory_provider_names"`
}

func init() { _ = json.Unmarshal(profileChannelsJSON, &profileChannels) }

type profileInfo struct {
	Name, Path                     string
	IsDefault, GatewayRunning      bool
	Model, Provider                string
	SkillCount                     int
	AliasName, AliasPath           string
	DistName, DistVersion, DistSrc string
	DisplayName                    string
}

func profilesRoot() string { return filepath.Join(home.DefaultRoot(), "profiles") }

// profileYAMLDict is profiles._load_yaml_dict: the mapping in a YAML file, else nil.
func profileYAMLDict(path string) *pyval.Map {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := pyval.FromYAML([]byte(strings.TrimPrefix(string(raw), "\ufeff")))
	if err != nil {
		return nil
	}
	if v == nil {
		return pyval.NewMap()
	}
	m, _ := v.(*pyval.Map)
	return m
}

func pyStrOrEmpty(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if b, ok := v.(bool); ok && !b {
		return ""
	}
	return pyval.Str(v)
}

// readConfigModel is profiles._read_config_model.
func readConfigModel(dir string) (model, provider string) {
	path := filepath.Join(dir, "config.yaml")
	if _, err := os.Stat(path); err != nil {
		return "", ""
	}
	user, err := config.LoadUser(path)
	if err != nil || user == nil {
		return "", ""
	}
	mv, _ := user.Get("model")
	switch m := mv.(type) {
	case string:
		return m, ""
	case *pyval.Map:
		d, _ := m.Get("default")
		if pyTruthy(d) {
			model = pyStrOrEmpty(d)
		} else {
			x, _ := m.Get("model")
			model = pyStrOrEmpty(x)
		}
		p, _ := m.Get("provider")
		return model, pyStrOrEmpty(p)
	}
	return "", ""
}

// readDistributionMeta is profiles._read_distribution_meta.
func readDistributionMeta(dir string) (name, version, source string) {
	d := profileYAMLDict(filepath.Join(dir, "distribution.yaml"))
	if d == nil {
		return "", "", ""
	}
	n, _ := d.Get("name")
	v, _ := d.Get("version")
	s, _ := d.Get("source")
	return pyStrOrEmpty(n), pyStrOrEmpty(v), pyStrOrEmpty(s)
}

// profileDisplayName is read_profile_meta(...)["display_name"].
func profileDisplayName(dir string) string {
	d := profileYAMLDict(filepath.Join(dir, "profile.yaml"))
	if d == nil {
		return ""
	}
	v, _ := d.Get("display_name")
	if !pyTruthy(v) {
		return ""
	}
	return strings.TrimSpace(pyval.Str(v))
}

// formatProfileLabel is profiles.format_profile_label.
func formatProfileLabel(name, display string) string {
	dn := strings.TrimSpace(display)
	if dn != "" && dn != name {
		return dn + " (" + name + ")"
	}
	return name
}

func countSkills(dir string) int {
	sd := filepath.Join(dir, "skills")
	if st, err := os.Stat(sd); err != nil || !st.IsDir() {
		return 0
	}
	return len(skills.IterSkillIndexFiles(sd))
}

func wrapperDir() string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, ".local", "bin")
}

// isOurWrapper is profiles._is_our_wrapper (first 8192 chars).
func isOurWrapper(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 8192*4)
	n, _ := f.Read(buf)
	s := strings.TrimPrefix(string(buf[:n]), "\ufeff")
	if r := []rune(s); len(r) > 8192 {
		s = string(r[:8192])
	}
	return strings.Contains(s, "hermes -p")
}

// buildAliasMap is profiles.build_alias_map.
func buildAliasMap() map[string]string {
	out := map[string]string{}
	ents, err := os.ReadDir(wrapperDir())
	if err != nil {
		return out
	}
	for _, e := range ents { // ReadDir is sorted like sorted(iterdir())
		p := filepath.Join(wrapperDir(), e.Name())
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() || filepath.Ext(e.Name()) != "" && !strings.HasPrefix(filepath.Ext(e.Name()), ".") {
			continue
		}
		if pathSuffix(e.Name()) != "" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		buf := make([]byte, 8192*4)
		n, _ := f.Read(buf)
		f.Close()
		raw := buf[:n]
		if !utf8.Valid(raw) && !utf8.Valid(trimIncompleteRune(raw)) {
			continue
		}
		content := strings.TrimPrefix(string(trimIncompleteRune(raw)), "\ufeff")
		if r := []rune(content); len(r) > 8192 {
			content = string(r[:8192])
		}
		idx := strings.Index(content, "hermes -p ")
		if idx < 0 {
			continue
		}
		rest := strings.Fields(content[idx+len("hermes -p "):])
		if len(rest) == 0 {
			continue
		}
		canon, err := home.NormalizeProfileName(rest[0])
		if err != nil {
			continue
		}
		alias := e.Name()
		if alias == canon {
			if _, ok := out[canon]; !ok {
				out[canon] = alias
			}
		} else {
			out[canon] = alias
		}
	}
	return out
}

// pathSuffix is pathlib's Path.suffix.
func pathSuffix(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

func trimIncompleteRune(b []byte) []byte {
	for k := 1; k <= 3 && k <= len(b); k++ {
		if utf8.Valid(b[:len(b)-k]) && !utf8.Valid(b) {
			if r, _ := utf8.DecodeLastRune(b[:len(b)-k+1]); r == utf8.RuneError {
				return b[:len(b)-k]
			}
		}
	}
	return b
}

func newProfileInfo(name, dir string, isDefault bool, alias string) profileInfo {
	p := profileInfo{Name: name, Path: dir, IsDefault: isDefault, AliasName: alias}
	p.Model, p.Provider = readConfigModel(dir)
	p.DistName, p.DistVersion, p.DistSrc = readDistributionMeta(dir)
	p.DisplayName = profileDisplayName(dir)
	if alias != "" {
		if w := filepath.Join(wrapperDir(), alias); isOurWrapper(w) {
			p.AliasPath = w
		}
	}
	p.GatewayRunning = gateway.ProbeHome(dir).Running
	p.SkillCount = countSkills(dir)
	return p
}

// namedProfileDirs is profiles._iter_named_profile_dirs.
func namedProfileDirs(incompleteOnly bool) []string {
	root := profilesRoot()
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		dir := filepath.Join(root, e.Name())
		if e.Name() == "default" || !home.ProfileIDRe.MatchString(e.Name()) {
			continue
		}
		if incompleteOnly && home.NamedProfileDeleteIncomplete(dir) || !incompleteOnly && home.NamedProfileIsLive(dir) {
			out = append(out, dir)
		}
	}
	return out
}

// listProfiles is profiles.list_profiles.
func listProfiles() []profileInfo {
	var out []profileInfo
	root := home.DefaultRoot()
	if st, err := os.Stat(root); err == nil && st.IsDir() {
		out = append(out, newProfileInfo("default", root, true, ""))
	}
	named := namedProfileDirs(false)
	if len(named) > 0 {
		am := buildAliasMap()
		for _, d := range named {
			canon, _ := home.NormalizeProfileName(filepath.Base(d))
			out = append(out, newProfileInfo(filepath.Base(d), d, false, am[canon]))
		}
	}
	return out
}

// activeProfileName is profiles.get_active_profile_name.
func activeProfileName() string { return gateway.ActiveProfileName() }

func isActiveProfile(p profileInfo, active string) bool {
	return p.Name == active || active == "default" && p.IsDefault
}

func cmdProfileStatus(c *Ctx) int {
	name := activeProfileName()
	var cur *profileInfo
	for _, p := range listProfiles() {
		if isActiveProfile(p, name) {
			p := p
			cur = &p
			break
		}
	}
	dn := ""
	if cur != nil {
		dn = cur.DisplayName
	}
	fmt.Fprintf(c.Stdout, "\nActive profile: %s\n", formatProfileLabel(name, dn))
	fmt.Fprintf(c.Stdout, "Path:           %s\n", home.Display())
	if cur != nil {
		if cur.Model != "" {
			fmt.Fprintf(c.Stdout, "Model:          %s%s\n", cur.Model, parenIf(cur.Provider))
		}
		fmt.Fprintf(c.Stdout, "Gateway:        %s\n", runningWord(cur.GatewayRunning))
		fmt.Fprintf(c.Stdout, "Skills:         %d installed\n", cur.SkillCount)
		if cur.AliasPath != "" {
			a := cur.AliasName
			if a == "" {
				a = cur.Name
			}
			fmt.Fprintf(c.Stdout, "Alias:          %s → hermes -p %s\n", a, cur.Name)
		}
	}
	fmt.Fprintln(c.Stdout)
	return 0
}

func parenIf(s string) string {
	if s == "" {
		return ""
	}
	return " (" + s + ")"
}

func runningWord(b bool) string {
	if b {
		return "running"
	}
	return "stopped"
}

func pyTrunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func deleteIncompleteMessage(canon, dir string) string {
	if dir == "" || !home.NamedProfileDeleteIncomplete(dir) {
		return ""
	}
	return fmt.Sprintf("Deletion of profile '%s' did not finish: %s still holds its files. "+
		"Finish it with `hermes profile delete %s`, or keep it with `hermes profile rename %s <new-name>`.", canon, dir, canon, canon)
}

func cmdProfileList(c *Ctx) int {
	profiles := listProfiles()
	active := activeProfileName()
	if len(profiles) == 0 {
		fmt.Fprintln(c.Stdout, "No profiles found.")
		return 0
	}
	w := c.Stdout
	fmt.Fprintf(w, "\n %s %s %s %s %s\n", pyLJust("Profile", 16), pyLJust("Model", 28), pyLJust("Gateway", 12), pyLJust("Alias", 12), "Distribution")
	fmt.Fprintf(w, " %s    %s    %s    %s    %s\n", strings.Repeat("─", 15), strings.Repeat("─", 27), strings.Repeat("─", 11), strings.Repeat("─", 11), strings.Repeat("─", 20))
	for _, p := range profiles {
		marker := "  "
		if isActiveProfile(p, active) {
			marker = " ◆"
		}
		model := p.Model
		if model == "" {
			model = "—"
		}
		alias := "—"
		if p.AliasPath != "" && !p.IsDefault {
			alias = p.AliasName
			if alias == "" {
				alias = p.Name
			}
		}
		dist := "—"
		if p.DistName != "" {
			v := p.DistVersion
			if v == "" {
				v = "?"
			}
			dist = pyTrunc(p.DistName+"@"+v, 30)
		}
		fmt.Fprintf(w, "%s%s %s %s %s %s\n", marker, pyLJust(formatProfileLabel(p.Name, p.DisplayName), 15), pyLJust(pyTrunc(model, 26), 28),
			pyLJust(runningWord(p.GatewayRunning), 12), pyLJust(alias, 12), dist)
	}
	unfinished := namedProfileDirs(true)
	for _, d := range unfinished {
		fmt.Fprintf(w, "  %s %s %s\n", pyLJust(filepath.Base(d), 15), pyLJust("—", 28), pyLJust("delete incomplete", 12))
	}
	fmt.Fprintln(w)
	for _, d := range unfinished {
		fmt.Fprintln(w, deleteIncompleteMessage(filepath.Base(d), d))
	}
	if len(unfinished) > 0 {
		fmt.Fprintln(w)
	}
	var lines []string
	var def *profileInfo
	for i := range profiles {
		if profiles[i].IsDefault {
			def = &profiles[i]
			break
		}
	}
	if def != nil {
		for _, p := range profiles {
			if p.IsDefault {
				continue
			}
			if shared := sharedChannelCredentials(p.Path, def.Path); len(shared) > 0 {
				// non_exclusive_platforms(home) discovers plugins under each profile's scope,
				// which runs ensure_hermes_home there.
				_ = home.EnsureSkeletonAt(p.Path)
				lines = append(lines, fmt.Sprintf("⚠ Profile '%s' shares its %s credential with default: the bot can "+
					"only belong to one profile. Give '%s' its own bot (hermes -p %s setup, or the "+
					"dashboard Messaging page) or remove the token from '%s'; a multiplexed gateway parks "+
					"the duplicate and `hermes gateway migrate --multiplex` refuses until it is gone.",
					p.Name, strings.Join(shared, ", "), p.Name, p.Name, p.Name))
			}
		}
		if len(lines) > 0 {
			lines = append(lines, "")
		}
	}
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
	return 0
}

// envValues is profile_channels._env_values over the credential keys.
func envValues(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for k, v := range dotenv.Parse(dotenv.DecodeBytes(raw)) {
		if _, ok := profileChannels.CredentialEnvKeys[k]; ok && strings.TrimSpace(v) != "" {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out
}

// configPlatformTokens is profile_channels._config_platform_tokens.
func configPlatformTokens(path string) map[string]string {
	out := map[string]string{}
	if _, err := os.Stat(path); err != nil {
		return out
	}
	user, err := config.LoadUser(path)
	if err != nil || user == nil {
		return out
	}
	var sections []any
	p, _ := user.Get("platforms")
	sections = append(sections, p)
	if g, ok := user.M["gateway"].(*pyval.Map); ok {
		gp, _ := g.Get("platforms")
		sections = append(sections, gp)
	}
	for _, s := range sections {
		sm, ok := s.(*pyval.Map)
		if !ok {
			continue
		}
		for _, pid := range sm.Keys {
			block, ok := sm.M[pid].(*pyval.Map)
			if !ok {
				continue
			}
			tok, _ := block.Get("token")
			if !pyTruthy(tok) {
				tok, _ = block.Get("api_key")
			}
			if ts, ok := tok.(string); ok && strings.TrimSpace(ts) != "" {
				out[pid] = strings.TrimSpace(ts)
			}
		}
	}
	return out
}

// sharedChannelCredentials is profile_channels.shared_channel_credentials.
func sharedChannelCredentials(dir, src string) []string {
	mine, theirs := envValues(filepath.Join(dir, ".env")), envValues(filepath.Join(src, ".env"))
	set := map[string]bool{}
	for k, v := range mine {
		if theirs[k] == v {
			set[profileChannels.CredentialEnvKeys[k]] = true
		}
	}
	mc, tc := configPlatformTokens(filepath.Join(dir, "config.yaml")), configPlatformTokens(filepath.Join(src, "config.yaml"))
	for pid, tok := range mc {
		if t, ok := tc[pid]; ok && t == tok {
			set[pid] = true
		}
	}
	for _, ne := range profileChannels.NonExclusive {
		delete(set, ne)
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// profileExists is profiles.profile_exists.
func profileExists(name string) bool {
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return false
	}
	if canon == "default" {
		return true
	}
	if !home.ProfileIDRe.MatchString(canon) {
		return false
	}
	return home.NamedProfileIsLive(filepath.Join(profilesRoot(), canon))
}

func profileDir(canon string) string {
	if canon == "default" {
		return home.DefaultRoot()
	}
	return filepath.Join(profilesRoot(), canon)
}

func cmdProfileUse(c *Ctx) int {
	name := strArg(c, "profile_name")
	canon, err := home.CanonValid(name)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if canon != "default" && !profileExists(canon) {
		msg := deleteIncompleteMessage(canon, profileDir(canon))
		if msg == "" {
			msg = fmt.Sprintf("Profile '%s' does not exist. Create it with: hermes profile create %s", canon, canon)
		}
		fmt.Fprintf(c.Stdout, "Error: %s\n", msg)
		return 1
	}
	path := filepath.Join(home.DefaultRoot(), "active_profile")
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if canon == "default" {
		os.Remove(path)
	} else {
		tmp := strings.TrimSuffix(path, filepath.Ext(path)) + ".tmp"
		if err := os.WriteFile(tmp, []byte(canon+"\n"), 0o666); err != nil {
			fmt.Fprintf(c.Stdout, "Error: %s\n", err)
			return 1
		}
		os.Rename(tmp, path)
	}
	if name == "default" {
		fmt.Fprintln(c.Stdout, "Switched to: default (~/.hermes)")
	} else {
		fmt.Fprintf(c.Stdout, "Switched to: %s\n", name)
	}
	return 0
}

func cmdProfileShow(c *Ctx) int {
	name := strArg(c, "profile_name")
	if !profileExists(name) {
		fmt.Fprintf(c.Stdout, "Error: Profile '%s' does not exist.\n", name)
		return 1
	}
	canon, _ := home.NormalizeProfileName(name)
	dir := profileDir(canon)
	model, provider := readConfigModel(dir)
	dn, dv, ds := readDistributionMeta(dir)
	alias := buildAliasMap()[canon]
	w := c.Stdout
	fmt.Fprintf(w, "\nProfile: %s\n", formatProfileLabel(name, profileDisplayName(dir)))
	fmt.Fprintf(w, "Path:    %s\n", dir)
	if model != "" {
		fmt.Fprintf(w, "Model:   %s%s\n", model, parenIf(provider))
	}
	fmt.Fprintf(w, "Gateway: %s\n", runningWord(gateway.ProbeHome(dir).Running))
	fmt.Fprintf(w, "Skills:  %d\n", countSkills(dir))
	fmt.Fprintf(w, ".env:    %s\n", existsWord(filepath.Join(dir, ".env")))
	fmt.Fprintf(w, "SOUL.md: %s\n", existsWord(filepath.Join(dir, "SOUL.md")))
	if dn != "" {
		v := dv
		if v == "" {
			v = "?"
		}
		fmt.Fprintf(w, "Distribution: %s@%s\n", dn, v)
		if ds != "" {
			fmt.Fprintf(w, "Installed from: %s\n", ds)
		}
		fmt.Fprintf(w, "  (run `hermes profile info %s` for full manifest)\n", name)
	}
	if alias != "" {
		fmt.Fprintf(w, "Alias:   %s → hermes -p %s  (%s)\n", alias, name, filepath.Join(wrapperDir(), alias))
	}
	fmt.Fprintln(w)
	return 0
}

func existsWord(p string) string {
	if _, err := os.Stat(p); err == nil {
		return "exists"
	}
	return "not configured"
}

const profileNameRule = "Use lowercase letters, numbers, '-' or '_', starting with a letter or number, up to 64 characters"

func strIn(s string, list []string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// validateAliasName is profiles.validate_alias_name.
func validateAliasName(name string) error {
	if !home.ProfileIDRe.MatchString(name) {
		return fmt.Errorf("Invalid alias name %s. %s.", pyRepr(name), profileNameRule)
	}
	return nil
}

func pyRepr(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		return "\"" + s + "\""
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "'", "\\'") + "'"
}

// checkAliasCollision is profiles.check_alias_collision.
func checkAliasCollision(name string) string {
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return err.Error()
	}
	if err := validateAliasName(canon); err != nil {
		return err.Error()
	}
	switch {
	case strIn(canon, profileChannels.ReservedNames):
		return fmt.Sprintf("'%s' is a reserved name", canon)
	case strIn(canon, profileChannels.HermesSubcommands):
		return fmt.Sprintf("'%s' conflicts with a hermes subcommand", canon)
	case strIn(canon, profileChannels.MemoryProviderNames):
		return fmt.Sprintf("'%s' conflicts with the `hermes %s` memory provider command", canon, canon)
	}
	if found, err := exec.LookPath(canon); err == nil {
		expected := filepath.Join(wrapperDir(), canon)
		if found == expected && isOurWrapper(expected) {
			return ""
		}
		return fmt.Sprintf("'%s' conflicts with an existing command (%s)", canon, found)
	}
	return ""
}

// shQuote is shlex.quote.
func shQuote(s string) string {
	if s == "" {
		return "''"
	}
	ok := true
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./-_", r)) {
			ok = false
			break
		}
	}
	if ok {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func cmdProfileAlias(c *Ctx) int {
	name := strArg(c, "profile_name")
	custom := strArg(c, "alias_name")
	alias := name
	if custom != "" {
		alias = custom
	}
	if err := validateAliasName(alias); err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if boolArg(c, "remove") {
		exists := profileExists(name)
		if custom != "" && !exists {
			fmt.Fprintf(c.Stdout, "Error: Profile '%s' does not exist.\n", name)
			return 1
		}
		removed := false
		if canon, err := home.NormalizeProfileName(alias); err == nil && validateAliasName(canon) == nil {
			if w := filepath.Join(wrapperDir(), canon); isOurWrapper(w) {
				removed = os.Remove(w) == nil
			}
		}
		switch {
		case removed:
			fmt.Fprintf(c.Stdout, "✓ Removed alias '%s'\n", alias)
		case !exists:
			fmt.Fprintf(c.Stdout, "Error: No alias '%s' and no profile '%s'. `hermes doctor` lists orphan aliases.\n", alias, name)
			return 1
		default:
			fmt.Fprintf(c.Stdout, "No alias '%s' found to remove.\n", alias)
		}
		return 0
	}
	if !profileExists(name) {
		fmt.Fprintf(c.Stdout, "Error: Profile '%s' does not exist.\n", name)
		return 1
	}
	if col := checkAliasCollision(alias); col != "" {
		fmt.Fprintf(c.Stdout, "Error: %s\n", col)
		return 1
	}
	canon, _ := home.NormalizeProfileName(alias)
	target := canon
	if custom != "" {
		target, _ = home.NormalizeProfileName(name)
	}
	wp, ok := createWrapperScript(c.Stdout, canon, target)
	if !ok {
		return 0
	}
	wd := wrapperDir()
	fmt.Fprintf(c.Stdout, "✓ Alias created: %s\n", wp)
	inPath := false
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		inPath = inPath || d == wd
	}
	if !inPath {
		fmt.Fprintf(c.Stdout, "⚠ %s is not in your PATH.\n", wd)
	}
	return 0
}

// createWrapperScript is profiles.create_wrapper_script (alias already validated).
func createWrapperScript(w io.Writer, canon, target string) (string, bool) {
	wd := wrapperDir()
	if err := os.MkdirAll(wd, 0o777); err != nil {
		fmt.Fprintf(w, "⚠ Could not create %s: %s\n", wd, err)
		return "", false
	}
	wp := filepath.Join(wd, canon)
	exe := "hermes"
	if p, err := exec.LookPath("hermes"); err == nil {
		exe = p
	}
	if err := os.WriteFile(wp, []byte("#!/bin/sh\nexec "+shQuote(exe)+" -p "+target+" \"$@\"\n"), 0o666); err != nil {
		fmt.Fprintf(w, "⚠ Could not create wrapper at %s: %s\n", wp, err)
		return "", false
	}
	if st, err := os.Stat(wp); err == nil {
		os.Chmod(wp, st.Mode().Perm()|0o111)
	}
	return wp, true
}

// removeWrapperScript is profiles.remove_wrapper_script.
func removeWrapperScript(name string) bool {
	canon, err := home.NormalizeProfileName(name)
	if err != nil || validateAliasName(canon) != nil {
		return false
	}
	w := filepath.Join(wrapperDir(), canon)
	if !isOurWrapper(w) {
		return false
	}
	return os.Remove(w) == nil
}

// distStr is profile_distribution._str: str(data.get(key) or default).
func distStr(m *pyval.Map, key, def string) string {
	v, _ := m.Get(key)
	if !pyTruthy(v) {
		return def
	}
	return pyval.Str(v)
}

func cmdProfileInfo(c *Ctx) int {
	name := strArg(c, "profile_name")
	die := func(msg string) int { fmt.Fprintf(c.Stdout, "Error: %s\n", msg); return 1 }
	canon, err := home.CanonValid(name)
	if err != nil {
		return die(err.Error())
	}
	dir := profileDir(canon)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return die(fmt.Sprintf("No profile named '%s'. See your profiles with: hermes profile list", canon))
	}
	mf := filepath.Join(dir, "distribution.yaml")
	if st, err := os.Stat(mf); err != nil || !st.Mode().IsRegular() {
		fmt.Fprintf(c.Stdout, "Profile '%s' is not a distribution (no distribution.yaml).\n", name)
		return 0
	}
	raw, _ := os.ReadFile(mf)
	v, err := pyval.FromYAML([]byte(strings.TrimPrefix(string(raw), "\ufeff")))
	if err != nil {
		return die(fmt.Sprintf("Failed to parse %s: %s", mf, err))
	}
	if v == nil {
		v = pyval.NewMap()
	}
	m, ok := v.(*pyval.Map)
	if !ok {
		return die(fmt.Sprintf("distribution.yaml must be a mapping, got %s", pyTypeName(v)))
	}
	if !pyTruthy(m.M["name"]) || strings.TrimSpace(distStr(m, "name", "")) == "" {
		return die("distribution.yaml missing 'name'")
	}
	envRaw := m.M["env_requires"]
	var envs []any
	if pyTruthy(envRaw) {
		l, ok := envRaw.([]any)
		if !ok {
			return die("env_requires must be a list")
		}
		envs = l
	}
	if d := m.M["distribution_owned"]; pyTruthy(d) {
		if _, ok := d.([]any); !ok {
			return die("distribution_owned must be a list")
		}
	}
	type envReq struct {
		name, desc string
		required   bool
		def        any
	}
	var reqs []envReq
	for _, e := range envs {
		em, ok := e.(*pyval.Map)
		if !ok {
			return die(fmt.Sprintf("env_requires entry must be a mapping, got %s", pyTypeName(e)))
		}
		n := strings.TrimSpace(distStr(em, "name", ""))
		if n == "" {
			return die("env_requires entry missing 'name'")
		}
		req := true
		if r, ok := em.M["required"]; ok {
			req = pyTruthy(r)
		}
		reqs = append(reqs, envReq{n, distStr(em, "description", ""), req, em.M["default"]})
	}
	w := c.Stdout
	fmt.Fprintf(w, "\nDistribution: %s\n", strings.TrimSpace(distStr(m, "name", "")))
	fmt.Fprintf(w, "Version:      %s\n", distStr(m, "version", "0.1.0"))
	for _, f := range [][2]string{{"description", "Description:  "}, {"author", "Author:       "}, {"license", "License:      "},
		{"hermes_requires", "Requires:     Hermes "}, {"source", "Source:       "}, {"installed_at", "Installed:    "}} {
		if v := distStr(m, f[0], ""); v != "" {
			fmt.Fprintf(w, "%s%s\n", f[1], v)
		}
	}
	if len(reqs) > 0 {
		fmt.Fprintln(w, "\nEnvironment variables:")
		for _, r := range reqs {
			tag := "required"
			if !r.required {
				tag = "optional"
			}
			line := fmt.Sprintf("  %s (%s)", r.name, tag)
			if r.desc != "" {
				line += " — " + r.desc
			}
			fmt.Fprintln(w, line)
			if r.def != nil {
				fmt.Fprintf(w, "      default: %s\n", pyval.Str(r.def))
			}
		}
	}
	fmt.Fprintln(w)
	return 0
}

func pyTypeName(v any) string {
	switch v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case int64, int:
		return "int"
	case float64:
		return "float"
	case []any:
		return "list"
	case *pyval.Map:
		return "dict"
	}
	return fmt.Sprintf("%T", v)
}
