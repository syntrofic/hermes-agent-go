package cli

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/profiledesc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/profile_cmd.py describe / rename / migrate-identity / purge-identity over
// profiles.py, profile_identity.py, persistence/sqlite/housekeeping/profile_identity.py and
// agent/checkpoints/manager_profile_rename.py.
func init() {
	Register("profile describe", withStartupHome(cmdProfileDescribe))
	Register("profile rename", withStartupHome(cmdProfileRename))
	Register("profile migrate-identity", withStartupHome(cmdProfileMigrateIdentity))
	Register("profile purge-identity", withStartupHome(cmdProfilePurgeIdentity))
}

// readProfileMetaMap is profiles._load_yaml_dict(profile.yaml) or {}.
func readProfileMetaMap(dir string) *pyval.Map {
	if m := profileYAMLDict(filepath.Join(dir, "profile.yaml")); m != nil {
		return m
	}
	return pyval.NewMap()
}

// metaStr is str(data.get(key) or "").strip().
func metaStr(m *pyval.Map, key string) string {
	v, _ := m.Get(key)
	if !pyTruthy(v) {
		return ""
	}
	return strings.TrimSpace(pyval.Str(v))
}

// cleanPreviousNames is profiles._clean_previous_names.
func cleanPreviousNames(raw any) []string {
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, item := range list {
		name := ""
		if pyTruthy(item) {
			name = strings.TrimSpace(pyval.Str(item))
		}
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

type profileMetaEdit struct {
	Description     *string
	DescriptionAuto *bool
	DisplayName     *string
	PreviousNames   []string
	SetPrevious     bool
}

// writeProfileMeta is profiles.write_profile_meta (atomic_yaml_write, safe_dump, insertion order).
func writeProfileMeta(dir string, e profileMetaEdit) error {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return fmt.Errorf("profile directory does not exist: %s", dir)
	}
	path := filepath.Join(dir, "profile.yaml")
	m := readProfileMetaMap(dir)
	if e.Description != nil {
		m.Set("description", strings.TrimSpace(*e.Description))
	}
	if e.DescriptionAuto != nil {
		m.Set("description_auto", *e.DescriptionAuto)
	}
	if e.DisplayName != nil {
		if d := strings.TrimSpace(*e.DisplayName); d != "" {
			m.Set("display_name", d)
		} else {
			m.Delete("display_name")
		}
	}
	if e.SetPrevious {
		cleaned := cleanPreviousNames(toAnyList(e.PreviousNames))
		if len(cleaned) > 0 {
			m.Set("previous_names", toAnyList(cleaned))
		} else {
			m.Delete("previous_names")
		}
	}
	text := "{}\n"
	if len(m.Keys) > 0 {
		text = pyval.YAMLDump(m) + "\n"
	}
	return atomicWriteFilePreserve(path, []byte(text))
}

func toAnyList(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

// describeTargetDir is profile_cmd._describe_target_dir.
func describeTargetDir(name string) (string, error) {
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return "", err
	}
	if canon == "default" {
		return home.Dir(), nil
	}
	if !home.ProfileIDRe.MatchString(canon) {
		return "", errors.New(home.InvalidProfileNameError(canon))
	}
	return filepath.Join(profilesRoot(), canon), nil
}

func cmdProfileDescribe(c *Ctx) int {
	all := boolArg(c, "all_missing")
	auto := boolArg(c, "auto")
	text := strArg(c, "text")
	name := strArg(c, "profile_name")
	die := func(msg string, code int) int { fmt.Fprintln(c.Stderr, msg); return code }
	switch {
	case all && !auto:
		return die("profile describe: --all requires --auto", 2)
	case all && (text != "" || name != ""):
		return die("profile describe: --all is mutually exclusive with a profile name / --text", 2)
	case !all && name == "":
		return die("profile describe: profile name is required (or --all --auto)", 2)
	case text != "" && auto:
		return die("profile describe: --text is mutually exclusive with --auto", 2)
	}
	if name != "" && text == "" && !auto {
		dir, err := describeTargetDir(name)
		if err != nil {
			return die("Error: "+err.Error(), 1)
		}
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return die(fmt.Sprintf("Error: profile '%s' not found", name), 1)
		}
		m := readProfileMetaMap(dir)
		desc := metaStr(m, "description")
		if desc == "" {
			fmt.Fprintf(c.Stdout, "(no description set for '%s')\n", name)
		} else {
			tag := ""
			if v, _ := m.Get("description_auto"); pyTruthy(v) {
				tag = "[auto] "
			}
			fmt.Fprintf(c.Stdout, "%s%s\n", tag, desc)
		}
		return 0
	}
	if text != "" {
		dir, err := describeTargetDir(name)
		if err == nil {
			f := false
			err = writeProfileMeta(dir, profileMetaEdit{Description: &text, DescriptionAuto: &f})
		}
		if err != nil {
			return die("Error: "+err.Error(), 1)
		}
		fmt.Fprintf(c.Stdout, "Description updated for '%s'.\n", name)
		return 0
	}
	return profileDescribeAuto(c, name, all, boolArg(c, "overwrite"))
}

func profileDescribeAuto(c *Ctx, name string, all, overwrite bool) int {
	targets := []string{name}
	if all {
		targets = nil
		for _, p := range listProfiles() {
			if !profiledesc.UserAuthored(p.Path) {
				targets = append(targets, p.Name)
			}
		}
		if len(targets) == 0 {
			fmt.Fprintln(c.Stderr, "All profiles already have descriptions.")
			return 0
		}
	}
	exit := 1
	for _, target := range targets {
		canon, err := home.NormalizeProfileName(target)
		if err != nil {
			fmt.Fprintf(c.Stderr, "profile describe %s: %v\n", target, err)
			continue
		}
		dir, err := describeTargetDir(canon)
		if err != nil {
			fmt.Fprintf(c.Stderr, "profile describe %s: %v\n", canon, err)
			continue
		}
		out := profiledesc.Describe(context.Background(), canon, dir, overwrite)
		if out.OK {
			fmt.Fprintf(c.Stdout, "Described '%s': %s\n", canon, *out.Description)
			exit = 0
		} else {
			fmt.Fprintf(c.Stderr, "profile describe %s: %s\n", canon, out.Reason)
		}
	}
	return exit
}

// ---- rename ----

func unknownProfileError(canon string) error {
	return fmt.Errorf("No profile named '%s'. See your profiles with: hermes profile list", canon)
}

func profileExistsError(canon, dir string) error {
	if msg := deleteIncompleteMessage(canon, dir); msg != "" {
		return errors.New(msg)
	}
	return fmt.Errorf("A profile named '%s' already exists. Switch to it with `hermes profile use %s`, see all profiles with `hermes profile list`, or choose a different name.", canon, canon)
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func cmdProfileRename(c *Ctx) int {
	oldName, newName := strArg(c, "old_name"), strArg(c, "new_name")
	newDir, err := renameProfile(c.Stdout, c.Stderr, oldName, newName)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if canon, _ := home.NormalizeProfileName(oldName); canon != "default" {
		fmt.Fprintf(c.Stdout, "\nProfile renamed: %s → %s\n", oldName, newName)
		fmt.Fprintf(c.Stdout, "Path: %s\n\n", newDir)
	}
	return 0
}

// setProfileDisplayName is profiles.set_profile_display_name.
func setProfileDisplayName(name, display string) (string, error) {
	canon, err := home.CanonValid(name)
	if err != nil {
		return "", err
	}
	dir := profileDir(canon)
	if !isDir(dir) {
		return "", unknownProfileError(canon)
	}
	cleaned := strings.TrimSpace(display)
	if n := len([]rune(cleaned)); n > 64 {
		return "", fmt.Errorf("Display name too long (%d chars, max 64).", n)
	}
	return cleaned, writeProfileMeta(dir, profileMetaEdit{DisplayName: &cleaned})
}

// renameProfile is profiles.rename_profile.
func renameProfile(out, errw io.Writer, oldName, newName string) (string, error) {
	return renameProfileMode(out, errw, oldName, newName, false)
}

func renameProfileMode(out, errw io.Writer, oldName, newName string, idleOnly bool) (string, error) {
	oldCanon, err := home.CanonValid(oldName)
	if err != nil {
		return "", err
	}
	if oldCanon == "default" {
		if strings.TrimSpace(newName) == "" {
			return "", errors.New("Display name cannot be empty.")
		}
		cleaned, err := setProfileDisplayName("default", newName)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(out, "✓ Display name set: %s (canonical id remains 'default')\n", cleaned)
		return home.DefaultRoot(), nil
	}
	newCanon, err := home.CanonValid(newName)
	if err != nil {
		return "", err
	}
	if newCanon == "default" {
		return "", errors.New("Cannot rename to 'default' — it is reserved.")
	}
	oldDir, newDir := profileDir(oldCanon), profileDir(newCanon)
	if !isDir(oldDir) {
		return "", unknownProfileError(oldCanon)
	}
	if lexists(newDir) {
		return "", profileExistsError(newCanon, newDir)
	}
	gwRunning := gateway.ProbeHome(oldDir).Running
	unfinished := lexists(profileTombstone(oldDir))
	serviceRemoved := false
	if idleOnly {
		if gwRunning || !waitGatewayLockFree(oldDir, 0) {
			return "", errors.New("Profile is in use")
		}
	} else {
		serviceRemoved = cleanupGatewayService(out, oldCanon, oldDir)
		if gwRunning {
			stopGatewayProcess(out, oldDir)
		}
	}
	liveMux := liveDefaultMultiplexer()
	if liveMux && !unfinished {
		markProfileDeleted(oldDir, false)
	}
	renamed := false
	var renameErr error
	if liveMux && !waitProfileUnowned(oldDir) {
		renameErr = errors.New("a running gateway still owns this profile; retry the rename once it settles")
	} else if err := os.Rename(oldDir, newDir); err != nil {
		if lexists(newDir) {
			renameErr = profileExistsError(newCanon, newDir)
		} else {
			renameErr = err
		}
	} else {
		renamed = true
	}
	if renamed {
		os.Remove(profileTombstone(oldDir))
		os.Remove(profileTombstone(newDir))
	} else {
		if !unfinished {
			if liveMux {
				os.Remove(profileTombstone(oldDir))
			}
			if serviceRemoved {
				fmt.Fprintf(out, "⚠ The gateway service was removed. Reinstall it with: hermes -p %s gateway install\n", oldCanon)
			}
		}
		return "", renameErr
	}
	fmt.Fprintf(out, "✓ Renamed %s → %s\n", filepath.Base(oldDir), filepath.Base(newDir))

	// _record_profile_rename: previous_names history (best-effort).
	hist := cleanPreviousNames(func() any { v, _ := readProfileMetaMap(newDir).Get("previous_names"); return v }())
	if !strIn(oldCanon, hist) {
		hist = append(hist, oldCanon)
	}
	_ = writeProfileMeta(newDir, profileMetaEdit{PreviousNames: hist, SetPrevious: true})

	removeWrapperScript(oldCanon)
	if col := checkAliasCollision(newCanon); col == "" {
		createWrapperScript(out, newCanon, newCanon)
		fmt.Fprintf(out, "✓ Alias updated: %s\n", newCanon)
	} else {
		fmt.Fprintf(out, "⚠ Cannot create alias '%s' — %s\n", newCanon, col)
	}
	retargetActiveProfile(out, oldCanon, newCanon, "✓ Active profile updated: "+newCanon)
	migrateProfileIdentity(out, errw, oldCanon, newCanon, liveMux)
	if serviceRemoved {
		fmt.Fprintf(out, "⚠ The gateway service was removed. Reinstall it with: hermes -p %s gateway install\n", newCanon)
	}
	return newDir, nil
}

func profileTombstone(dir string) string {
	return filepath.Join(filepath.Dir(dir), ".deleted", filepath.Base(dir))
}

// markProfileDeleted is hermes_constants.mark_named_profile_deleted.
func markProfileDeleted(dir string, incomplete bool) {
	m := profileTombstone(dir)
	os.MkdirAll(filepath.Dir(m), 0o777)
	body := "deleted\n"
	if incomplete {
		body = "incomplete\n"
	}
	os.WriteFile(m, []byte(body), 0o666)
}

// retargetActiveProfile is profiles._retarget_active_profile.
func retargetActiveProfile(out io.Writer, old, newName, msg string) {
	path := filepath.Join(home.DefaultRoot(), "active_profile")
	raw, err := os.ReadFile(path)
	cur := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if err != nil || cur == "" {
		cur = "default"
	}
	if cur != old {
		return
	}
	if newName == "default" {
		os.Remove(path)
	} else {
		if !profileExists(newName) {
			return
		}
		tmp := strings.TrimSuffix(path, filepath.Ext(path)) + ".tmp"
		if os.WriteFile(tmp, []byte(newName+"\n"), 0o666) != nil || os.Rename(tmp, path) != nil {
			return
		}
	}
	fmt.Fprintln(out, msg)
}

// liveDefaultMultiplexer is profiles._live_default_multiplexer: a live default gateway that
// recorded served_profiles in gateway_state.json.
func liveDefaultMultiplexer() bool {
	root := home.DefaultRoot()
	if !gateway.ProbeHome(root).Running {
		return false
	}
	v := readJSONFile(filepath.Join(root, "gateway_state.json"))
	m, ok := v.(*pyval.Map)
	if !ok {
		return false
	}
	served, _ := m.Get("served_profiles")
	_, isList := served.([]any)
	return isList
}

func readJSONFile(path string) any {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(raw), "\ufeff")))
	if err != nil {
		return nil
	}
	return v
}

// waitProfileUnowned is profiles_remove.wait_profile_unowned.
func waitProfileUnowned(dir string) bool { return waitGatewayLockFree(dir, 60*time.Second) }

// ---- gateway service / process cleanup ----

func profileServiceName(dir string) string {
	if filepath.Base(filepath.Dir(dir)) == "profiles" {
		return "hermes-gateway-" + filepath.Base(dir)
	}
	sum := sha256.Sum256([]byte(dir))
	return "hermes-gateway-" + hex.EncodeToString(sum[:])[:8]
}

func accountHome() string {
	if u, err := userLookupHome(); err == nil && u != "" {
		return u
	}
	h, _ := os.UserHomeDir()
	return h
}

func userSystemdUnitDir() string {
	if x := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); x != "" {
		return filepath.Join(x, "systemd", "user")
	}
	return filepath.Join(accountHome(), ".config", "systemd", "user")
}

// unitPinnedHome is gateway._unit_environment_value(unit, "HERMES_HOME").
func unitPinnedHome(unit string) string {
	raw, err := os.ReadFile(unit)
	if err != nil {
		return ""
	}
	val := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "Environment=") {
			continue
		}
		for _, tok := range splitUnitWords(strings.TrimPrefix(line, "Environment=")) {
			if k, v, ok := strings.Cut(tok, "="); ok && k == "HERMES_HOME" {
				val = v
			}
		}
	}
	return val
}

func splitUnitWords(s string) []string {
	var out []string
	var cur strings.Builder
	quote := rune(0)
	for _, r := range s {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == 0 && (r == '"' || r == '\''):
			quote = r
		case quote == 0 && (r == ' ' || r == '\t'):
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func resolvePath(p string) string {
	if strings.HasPrefix(p, "~") {
		h, _ := os.UserHomeDir()
		p = h + p[1:]
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	if r, err := filepath.EvalSymlinks(abs); err == nil {
		return r
	}
	return abs
}

// ownedByProfile is profiles_service_cleanup.owned_by_profile.
func ownedByProfile(out io.Writer, unit, dir string) bool {
	raw := strings.TrimSpace(unitPinnedHome(unit))
	if raw == "" || resolvePath(raw) == resolvePath(dir) {
		return true
	}
	fmt.Fprintf(out, "↷ %s runs HERMES_HOME=%s, not %s: another install's service, left alone\n", unit, raw, dir)
	return false
}

func runQuiet(timeout time.Duration, name string, args ...string) int {
	cmd := exec.Command(name, args...)
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return -1
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			return -1
		}
		return 0
	case <-time.After(timeout):
		cmd.Process.Kill()
		return -1
	}
}

// cleanupGatewayService is profiles._cleanup_gateway_service (Linux arm: user + system units).
func cleanupGatewayService(out io.Writer, name, dir string) bool {
	svc := profileServiceName(dir)
	removed := false
	unit := filepath.Join(userSystemdUnitDir(), svc+".service")
	if _, err := os.Stat(unit); err == nil && ownedByProfile(out, unit, dir) {
		runQuiet(10*time.Second, "systemctl", "--user", "disable", svc)
		runQuiet(10*time.Second, "systemctl", "--user", "stop", svc)
		os.Remove(unit)
		runQuiet(10*time.Second, "systemctl", "--user", "daemon-reload")
		fmt.Fprintf(out, "✓ Service %s removed\n", svc)
		removed = true
	}
	sys := filepath.Join("/etc/systemd/system", svc+".service")
	if _, err := os.Stat(sys); err == nil && ownedByProfile(out, sys, dir) {
		if os.Geteuid() != 0 {
			fmt.Fprintf(out, "⚠ System service %s remains at %s; it will restart the removed profile at boot.\n", svc, sys)
			fmt.Fprintf(out, "  Remove it with: sudo systemctl disable --now %s && sudo rm %s && sudo systemctl daemon-reload\n", svc, sys)
		} else {
			runQuiet(30*time.Second, "systemctl", "disable", svc)
			code := runQuiet(30*time.Second, "systemctl", "stop", svc)
			os.Remove(sys)
			runQuiet(30*time.Second, "systemctl", "daemon-reload")
			if code != 0 {
				fmt.Fprintf(out, "⚠ System service %s unit removed, but `systemctl stop` exited %d; its gateway may still be running. Stop it with: sudo systemctl stop %s\n", svc, code, svc)
			} else {
				fmt.Fprintf(out, "✓ System service %s removed\n", svc)
			}
			removed = true
		}
	}
	return removed
}

// stopGatewayProcess is profiles._stop_gateway_process.
func stopGatewayProcess(out io.Writer, dir string) {
	raw, err := os.ReadFile(filepath.Join(dir, "gateway.pid"))
	if err != nil {
		return
	}
	text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	pid := 0
	recorded := ""
	if strings.HasPrefix(text, "{") {
		if m, ok := readJSONText(text).(*pyval.Map); ok {
			if v, ok := m.Get("pid"); ok {
				pid, _ = strconv.Atoi(pyval.Str(v))
			}
			if v, ok := m.Get("hermes_home"); ok {
				recorded = pyval.Str(v)
			}
		}
	} else {
		pid, _ = strconv.Atoi(text)
	}
	if pid <= 0 {
		fmt.Fprintf(out, "⚠ Could not stop gateway: invalid PID record\n")
		return
	}
	if recorded != "" && resolvePath(recorded) != resolvePath(dir) {
		fmt.Fprintf(out, "✗ Refusing to stop PID %d: its recorded HERMES_HOME belongs to a different profile than %s (stale/poisoned PID record, #89315).\n", pid, dir)
		return
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		fmt.Fprintln(out, "✓ Gateway already stopped")
		return
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if syscall.Kill(pid, 0) != nil {
			fmt.Fprintf(out, "✓ Gateway stopped (PID %d)\n", pid)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	fmt.Fprintf(out, "✓ Gateway force-stopped (PID %d)\n", pid)
}

func readJSONText(s string) any {
	v, err := pyval.FromJSON([]byte(s))
	if err != nil {
		return nil
	}
	return v
}

// ---- identity migration / purge ----

func cmdProfileMigrateIdentity(c *Ctx) int {
	oldName, newName := strArg(c, "old_name"), strArg(c, "new_name")
	oldCanon, err := home.CanonValid(oldName)
	var newCanon string
	if err == nil {
		newCanon, err = home.CanonValid(newName)
	}
	if err == nil && (oldCanon == "default" || newCanon == "default") {
		err = errors.New("Identity migration applies to named profiles only.")
	}
	if err == nil && !isDir(profileDir(newCanon)) {
		err = unknownProfileError(newCanon)
	}
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if !migrateProfileIdentity(c.Stdout, c.Stderr, oldCanon, newCanon, liveDefaultMultiplexer()) {
		fmt.Fprintf(c.Stderr, "Error: session identity was not migrated. Restart or stop the gateway, then run:\n    hermes profile migrate-identity %s %s\n", oldName, newName)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ Session/routing identity migrated: %s → %s\n", oldName, newName)
	return 0
}

func cmdProfilePurgeIdentity(c *Ctx) int {
	name := strArg(c, "profile_name")
	canon, err := home.CanonValid(name)
	if err == nil && canon == "default" {
		err = errors.New("Identity purge applies to named profiles only.")
	}
	if err == nil && profileExists(canon) {
		err = fmt.Errorf("Profile '%s' exists; purge-identity only settles the identity of a delete that has already completed.", canon)
	}
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	if !purgeProfileIdentity(c.Stderr, canon, liveDefaultMultiplexer()) {
		fmt.Fprintf(c.Stderr, "Error: session identity was not purged. Restart or stop the gateway, then run:\n    hermes profile purge-identity %s\n", name)
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ Session/routing identity purged: %s\n", name)
	return 0
}

// identityStores are the state.db files of persistence_assembly.profile_scope(root) and of the profile.
func identityStores(canon string) []string {
	var out []string
	for _, h := range []string{home.DefaultRoot(), profileDir(canon)} {
		p := filepath.Join(h, "state.db")
		if st, err := os.Stat(p); err == nil && st.Size() > 0 {
			out = append(out, p)
		}
	}
	return out
}

func sqliteErrText(err error) string {
	msg := err.Error()
	if i := strings.Index(msg, "SQL logic error: "); i >= 0 {
		msg = msg[i+len("SQL logic error: "):]
		if j := strings.LastIndex(msg, " ("); j >= 0 {
			msg = msg[:j]
		}
	}
	return "OperationalError: " + msg
}

func withStateTx(path string, fn func(*sql.Tx) error) error {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

func tableSet(tx *sql.Tx) map[string]bool {
	out := map[string]bool{}
	rows, err := tx.Query("SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out[n] = true
	}
	return out
}

func tableColumns(tx *sql.Tx, table string) map[string]bool {
	out := map[string]bool{}
	rows, err := tx.Query(fmt.Sprintf("PRAGMA table_info('%s')", table))
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt any
		rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk)
		out[name] = true
	}
	return out
}

func optionalTableColumns(tx *sql.Tx, existing map[string]bool) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, t := range []string{"telegram_dm_topic_mode", "telegram_dm_topic_bindings", "delivery_obligations"} {
		if existing[t] {
			out[t] = tableColumns(tx, t)
		}
	}
	return out
}

func movedKey(key any, old, newName string) (string, bool) {
	s, ok := key.(string)
	ns := "agent:" + old + ":"
	if !ok || !strings.HasPrefix(s, ns) {
		return "", false
	}
	return "agent:" + newName + ":" + s[len(ns):], true
}

func rekeyEntry(entry *pyval.Map, old, newName string) bool {
	changed := false
	if v, _ := entry.Get("session_key"); v != nil {
		if k, ok := movedKey(v, old, newName); ok {
			entry.Set("session_key", k)
			changed = true
		}
	}
	if o, _ := entry.Get("origin"); o != nil {
		if om, ok := o.(*pyval.Map); ok {
			if p, _ := om.Get("profile"); p == old {
				om.Set("profile", newName)
				changed = true
			}
		}
	}
	return changed
}

type identityCollision struct{ msg string }

func (e identityCollision) Error() string { return e.msg }

func rekeyStore(tx *sql.Tx, old, newName string) error {
	oldNS, newNS := "agent:"+old+":", "agent:"+newName+":"
	n := len(oldNS)
	existing := tableSet(tx)
	topic := optionalTableColumns(tx, existing)
	var scope, key string
	err := tx.QueryRow("SELECT old.scope, ? || substr(old.session_key, ?) FROM gateway_routing AS old JOIN gateway_routing AS target "+
		"ON target.scope = old.scope AND target.session_key = ? || substr(old.session_key, ?) WHERE substr(old.session_key, 1, ?) = ? LIMIT 1",
		newNS, n+1, newNS, n+1, n, oldNS).Scan(&scope, &key)
	if err == nil {
		return identityCollision{fmt.Sprintf("profile routing collision in scope %s: %s", pyRepr(scope), pyRepr(key))}
	} else if err != sql.ErrNoRows {
		return err
	}
	for _, tc := range []struct {
		table string
		cols  []string
	}{{"telegram_dm_topic_mode", []string{"chat_id"}}, {"telegram_dm_topic_bindings", []string{"chat_id", "thread_id"}}} {
		if !topic[tc.table]["profile_name"] {
			continue
		}
		var eq []string
		for _, c := range tc.cols {
			eq = append(eq, fmt.Sprintf("target.%s = old.%s", c, c))
		}
		var one int
		err := tx.QueryRow(fmt.Sprintf("SELECT 1 FROM %s AS old JOIN %s AS target ON target.profile_name = ? AND %s WHERE old.profile_name = ? LIMIT 1",
			tc.table, tc.table, strings.Join(eq, " AND ")), newName, old).Scan(&one)
		if err == nil {
			return identityCollision{"profile identity collision in " + tc.table}
		}
	}
	execs := []struct {
		q    string
		args []any
	}{
		{"UPDATE sessions SET profile_name = ? WHERE profile_name = ?", []any{newName, old}},
		{"UPDATE gateway_heartbeats SET profile = ? WHERE profile = ?", []any{newName, old}},
		{"UPDATE sessions SET session_key = ? || substr(session_key, ?) WHERE substr(session_key, 1, ?) = ?", []any{newNS, n + 1, n, oldNS}},
	}
	for _, e := range execs {
		if _, err := tx.Exec(e.q, e.args...); err != nil {
			return err
		}
	}
	type row struct{ id, js string }
	var origins []row
	rows, err := tx.Query("SELECT id, origin_json FROM sessions WHERE origin_json IS NOT NULL")
	if err != nil {
		return err
	}
	for rows.Next() {
		var r row
		rows.Scan(&r.id, &r.js)
		origins = append(origins, r)
	}
	rows.Close()
	for _, r := range origins {
		m, ok := readJSONText(r.js).(*pyval.Map)
		if !ok {
			continue
		}
		if p, _ := m.Get("profile"); p == old {
			m.Set("profile", newName)
			if _, err := tx.Exec("UPDATE sessions SET origin_json = ? WHERE id = ?", pyval.JSONDumps(m), r.id); err != nil {
				return err
			}
		}
	}
	if existing["delivery_obligations"] {
		if topic["delivery_obligations"]["adapter_profile"] {
			if _, err := tx.Exec("UPDATE delivery_obligations SET adapter_profile = ? WHERE adapter_profile = ?", newName, old); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("UPDATE delivery_obligations SET session_key = ? || substr(session_key, ?) WHERE substr(session_key, 1, ?) = ?", newNS, n+1, n, oldNS); err != nil {
			return err
		}
	}
	for _, t := range []string{"telegram_dm_topic_mode", "telegram_dm_topic_bindings"} {
		if topic[t]["profile_name"] {
			if _, err := tx.Exec(fmt.Sprintf("UPDATE %s SET profile_name = ? WHERE profile_name = ?", t), newName, old); err != nil {
				return err
			}
		}
	}
	if topic["telegram_dm_topic_bindings"]["session_key"] {
		if _, err := tx.Exec("UPDATE telegram_dm_topic_bindings SET session_key = ? || substr(session_key, ?) WHERE substr(session_key, 1, ?) = ?", newNS, n+1, n, oldNS); err != nil {
			return err
		}
	}
	type rrow struct {
		rowid int64
		key   string
		js    sql.NullString
	}
	var routing []rrow
	rows, err = tx.Query("SELECT rowid, session_key, entry_json FROM gateway_routing WHERE substr(session_key, 1, ?) = ?", n, oldNS)
	if err != nil {
		return err
	}
	for rows.Next() {
		var r rrow
		rows.Scan(&r.rowid, &r.key, &r.js)
		routing = append(routing, r)
	}
	rows.Close()
	for _, r := range routing {
		newJS := r.js
		if r.js.Valid && r.js.String != "" {
			if m, ok := readJSONText(r.js.String).(*pyval.Map); ok {
				rekeyEntry(m, old, newName)
				newJS = sql.NullString{String: pyval.JSONDumps(m), Valid: true}
			}
		}
		if _, err := tx.Exec("UPDATE gateway_routing SET session_key = ?, entry_json = ? WHERE rowid = ?", newNS+r.key[n:], newJS, r.rowid); err != nil {
			return err
		}
	}
	for _, prefix := range []string{"gateway.api.binding.v1.", "gateway.local_policy.v1:"} {
		type kv struct{ k, v string }
		var metas []kv
		rows, err := tx.Query("SELECT key, value FROM state_meta WHERE key GLOB ?", prefix+"*")
		if err != nil {
			return err
		}
		for rows.Next() {
			var r kv
			var v sql.NullString
			rows.Scan(&r.k, &v)
			r.v = v.String
			metas = append(metas, r)
		}
		rows.Close()
		for _, r := range metas {
			m, ok := readJSONText(r.v).(*pyval.Map)
			if !ok {
				continue
			}
			changed := false
			if v, _ := m.Get("route"); v != nil {
				if k, ok := movedKey(v, old, newName); ok {
					m.Set("route", k)
					changed = true
				}
			}
			if e, _ := m.Get("entry"); e != nil {
				if em, ok := e.(*pyval.Map); ok && rekeyEntry(em, old, newName) {
					changed = true
				}
			}
			if changed {
				if _, err := tx.Exec("UPDATE state_meta SET value=? WHERE key=?", pyval.JSONDumps(m), r.k); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func purgeStore(tx *sql.Tx, name string) error {
	ns := "agent:" + name + ":"
	n := len(ns)
	existing := tableSet(tx)
	topic := optionalTableColumns(tx, existing)
	if existing["gateway_routing"] {
		if _, err := tx.Exec("DELETE FROM gateway_routing WHERE substr(session_key, 1, ?) = ?", n, ns); err != nil {
			return err
		}
	}
	if existing["gateway_heartbeats"] {
		if _, err := tx.Exec("DELETE FROM gateway_heartbeats WHERE profile = ?", name); err != nil {
			return err
		}
	}
	if existing["delivery_obligations"] {
		now := float64(time.Now().UnixNano()) / 1e9
		var err error
		if topic["delivery_obligations"]["adapter_profile"] {
			_, err = tx.Exec("UPDATE delivery_obligations SET state='abandoned', updated_at=? WHERE (adapter_profile = ? OR substr(session_key, 1, ?) = ?) AND state NOT IN ('delivered', 'abandoned')", now, name, n, ns)
		} else {
			_, err = tx.Exec("UPDATE delivery_obligations SET state='abandoned', updated_at=? WHERE (substr(session_key, 1, ?) = ?) AND state NOT IN ('delivered', 'abandoned')", now, n, ns)
		}
		if err != nil {
			return err
		}
	}
	if topic["telegram_dm_topic_mode"]["profile_name"] {
		if _, err := tx.Exec("DELETE FROM telegram_dm_topic_mode WHERE profile_name = ?", name); err != nil {
			return err
		}
	}
	if bc := topic["telegram_dm_topic_bindings"]; bc["session_key"] {
		var err error
		if bc["profile_name"] {
			_, err = tx.Exec("DELETE FROM telegram_dm_topic_bindings WHERE profile_name = ? OR substr(session_key, 1, ?) = ?", name, n, ns)
		} else {
			_, err = tx.Exec("DELETE FROM telegram_dm_topic_bindings WHERE substr(session_key, 1, ?) = ?", n, ns)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func identityErrText(err error) string {
	if c, ok := err.(identityCollision); ok {
		return "ValueError: " + c.msg
	}
	return sqliteErrText(err)
}

// controlSocketFailure is the official reason when the live gateway does not answer the
// profile-identity control verb (the Go build has no gateway control-socket client yet).
const controlSocketFailure = "no response from gateway control socket"

// migrateProfileIdentity is profile_identity._migrate_profile_identity.
func migrateProfileIdentity(out, errw io.Writer, old, newName string, liveMux bool) bool {
	ok := migrateCheckpointIdentity(out, errw, old, newName)
	if liveMux {
		fmt.Fprintf(errw, "⚠ Profile was renamed, but the live gateway could not migrate session identity (%s). Restart the gateway, then run:\n    hermes profile migrate-identity %s %s\n", controlSocketFailure, old, newName)
		return false
	}
	for _, p := range identityStores(newName) {
		if err := withStateTx(p, func(tx *sql.Tx) error { return rekeyStore(tx, old, newName) }); err != nil {
			ok = false
			fmt.Fprintf(errw, "⚠ Profile was renamed, but identity migration failed for %s: %s\n", p, identityErrText(err))
		}
	}
	return ok
}

// purgeProfileIdentity is profile_identity._purge_profile_identity.
func purgeProfileIdentity(errw io.Writer, canon string, liveMux bool) bool {
	if liveMux {
		fmt.Fprintf(errw, "⚠ Profile was deleted, but the live gateway could not purge its session identity (%s). Restart the gateway, then run:\n    hermes profile purge-identity %s\n", controlSocketFailure, canon)
		return false
	}
	ok := true
	for _, p := range identityStores(canon) {
		if err := withStateTx(p, func(tx *sql.Tx) error { return purgeStore(tx, canon) }); err != nil {
			ok = false
			fmt.Fprintf(errw, "⚠ Profile was deleted, but identity purge failed for %s: %s\n", p, identityErrText(err))
		}
	}
	return ok
}

// ---- checkpoint identity (manager_profile_rename) ----

func ckptProjectHash(workdir string) string {
	sum := sha256.Sum256([]byte(resolvePath(workdir)))
	return hex.EncodeToString(sum[:])[:16]
}

// jsonDumpsASCII is json.dumps(v) (ensure_ascii=True).
func jsonDumpsASCII(v any) string { return asciiEscape(pyval.JSONDumps(v)) }

func relUnder(p, root string) (string, bool) {
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

func migrateCheckpointIdentity(out, errw io.Writer, old, newName string) bool {
	// The old directory has already moved. Resolve its surviving ancestors
	// even when the final path no longer exists (e.g. /var on macOS).
	oldRoot, newRoot := pyRealpath(profileDir(old)), pyRealpath(profileDir(newName))
	store := filepath.Join(newRoot, "checkpoints", "store")
	migrated, errs := 0, 0
	if _, err := os.Stat(filepath.Join(store, "HEAD")); err == nil {
		if _, err := exec.LookPath("git"); err != nil {
			errs = 1
		} else {
			for _, pm := range listCkptProjects(store) {
				wd, _ := pm.Meta["workdir"].(string)
				if wd == "" {
					continue
				}
				oldWD := pyRealpath(resolvePath(wd))
				rel, ok := relUnder(oldWD, oldRoot)
				if !ok {
					continue
				}
				newWD := filepath.Join(newRoot, rel)
				if !isDir(newWD) {
					continue
				}
				if err := rekeyCkptProject(store, pm.Hash, resolvePath(wd), newWD); err != nil {
					errs++
				} else {
					migrated++
				}
			}
		}
	}
	if migrated > 0 {
		fmt.Fprintf(out, "✓ Checkpoint identity updated: %d project(s)\n", migrated)
	}
	if errs == 0 {
		return true
	}
	fmt.Fprintf(errw, "⚠ Profile was renamed, but checkpoint identity migration failed for %d project(s). Retry with:\n    hermes profile migrate-identity %s %s\n", errs, old, newName)
	return false
}

func ckptRefTip(store, workdir, ref string) string {
	ok, outp, _ := ckptRunGit([]string{"rev-parse", "--verify", ref + "^{commit}"}, store, workdir, ckptGitTimeout(), nil)
	if !ok {
		return ""
	}
	return strings.TrimSpace(outp)
}

func rekeyCkptProject(store, oldHash, oldWD, newWD string) error {
	newHash := ckptProjectHash(newWD)
	oldRef, newRef := "refs/hermes/"+oldHash, "refs/hermes/"+newHash
	oldTip, newTip := ckptRefTip(store, newWD, oldRef), ckptRefTip(store, newWD, newRef)
	if oldTip != "" && newTip != "" {
		if ok, _, _ := ckptRunGit([]string{"merge-base", "--is-ancestor", oldTip, newTip}, store, newWD, ckptGitTimeout(), nil); !ok {
			return fmt.Errorf("target identity already exists: %s does not descend from %s", newRef, oldRef)
		}
	}
	metaPath := filepath.Join(store, "projects", newHash+".json")
	if _, err := os.Stat(metaPath); err != nil {
		src, _ := readJSONFile(filepath.Join(store, "projects", oldHash+".json")).(*pyval.Map)
		nm := pyval.NewMap()
		if src != nil {
			for _, k := range src.Keys {
				if k != "_hash" {
					v, _ := src.Get(k)
					nm.Set(k, v)
				}
			}
		}
		nm.Set("workdir", newWD)
		var st syscall.Stat_t
		if syscall.Stat(filepath.Dir(newWD), &st) == nil && st.Dev != 0 && st.Ino != 0 {
			nm.Set("workdir_parent_dev", int64(st.Dev))
			nm.Set("workdir_parent_ino", int64(st.Ino))
		}
		os.MkdirAll(filepath.Dir(metaPath), 0o777)
		if err := os.WriteFile(metaPath, []byte(jsonDumpsASCII(nm)), 0o666); err != nil {
			return err
		}
	}
	oldLedger := filepath.Join(store, "ledgers", oldHash+".json")
	if _, err := os.Stat(oldLedger); err == nil {
		ledger := pyval.NewMap()
		if m, ok := readJSONFile(oldLedger).(*pyval.Map); ok {
			for _, k := range m.Keys {
				v, _ := m.Get(k)
				if rel, ok := relUnder(k, oldWD); ok && filepath.IsAbs(k) {
					ledger.Set(filepath.Join(newWD, rel), v)
				} else {
					ledger.Set(k, v)
				}
			}
		}
		if m, ok := readJSONFile(filepath.Join(store, "ledgers", newHash+".json")).(*pyval.Map); ok {
			for _, k := range m.Keys {
				v, _ := m.Get(k)
				ledger.Set(k, v)
			}
		}
		np := filepath.Join(store, "ledgers", newHash+".json")
		os.MkdirAll(filepath.Dir(np), 0o777)
		tmp := strings.TrimSuffix(np, ".json") + ".json.tmp"
		if os.WriteFile(tmp, []byte(jsonDumpsASCII(ledger)), 0o666) == nil {
			os.Rename(tmp, np)
		}
	}
	if oldTip != "" {
		if newTip == "" {
			if ok, _, e := ckptRunGit([]string{"update-ref", newRef, oldTip}, store, newWD, ckptGitTimeout(), nil); !ok {
				return fmt.Errorf("could not create %s: %s", newRef, e)
			}
		}
		if ok, _, _ := ckptRunGit([]string{"update-ref", "-d", oldRef}, store, filepath.Dir(store), ckptGitTimeout(), nil); !ok {
			return fmt.Errorf("could not delete %s", oldRef)
		}
	}
	os.Remove(filepath.Join(store, "projects", oldHash+".json"))
	os.Remove(oldLedger)
	os.Remove(filepath.Join(store, "indexes", oldHash))
	return nil
}
