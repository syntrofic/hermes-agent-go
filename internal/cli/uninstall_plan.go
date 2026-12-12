package cli

import (
	"bytes"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

var uninstallPlatform = runtime.GOOS
var uninstallExecutable = os.Executable

//go:embed uninstall_refusals.json
var uninstallMessages []byte

type uninstallLayout struct {
	base, dir, project, desktop, record, steward, executable string
	gui, packaged                                            []string
	installed, named                                         bool
}

func uninstallExists(path string) bool { _, err := os.Lstat(path); return err == nil }
func uninstallRegular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func uninstallResolved(raw string) (string, error) {
	absolute, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(absolute)
	if os.IsNotExist(err) {
		return filepath.Clean(absolute), nil
	}
	return real, err
}

func uninstallDetect() (uninstallLayout, error) {
	var l uninstallLayout
	base, err := os.UserHomeDir()
	if err != nil || base == "" {
		return l, errors.New("could not determine user home")
	}
	if l.base, err = uninstallResolved(base); err != nil {
		return l, err
	}
	if l.dir, err = uninstallResolved(home.Dir()); err != nil {
		return l, err
	}
	l.named = filepath.Base(filepath.Dir(l.dir)) == "profiles"
	l.project = filepath.Join(l.dir, "hermes-agent")
	l.steward = "unknown"
	l.desktop = filepath.Join(l.base, ".config", "Hermes")
	l.record = filepath.Join(l.dir, "desktop-installed-apps.json")
	if uninstallPlatform == "darwin" {
		l.desktop = filepath.Join(l.base, "Library", "Application Support", "Hermes")
		app := filepath.Join(l.base, "Applications", "Hermes.app")
		if uninstallRegular(filepath.Join(app, "Contents", "Info.plist")) {
			l.packaged = append(l.packaged, app)
		}
	}
	for _, entry := range []string{"hermes_cli", "venv", ".venv"} {
		if info, err := os.Lstat(filepath.Join(l.project, entry)); err == nil && info.IsDir() {
			l.installed = true
		}
	}
	if l.installed && uninstallExists(filepath.Join(l.project, ".git")) {
		l.steward = "git"
	} else {
		var stamp struct{ Distribution string }
		if b, err := os.ReadFile(filepath.Join(l.project, "install-stamp.json")); err == nil && json.Unmarshal(b, &stamp) == nil && stamp.Distribution != "" && stamp.Distribution != "git" {
			l.steward = stamp.Distribution
		}
	}
	// A native installation may be a single executable in an owned bin directory.
	// Never infer a checkout from the working directory or delete its parent.
	if exe, err := uninstallExecutable(); err == nil {
		if path, err := filepath.EvalSymlinks(exe); err == nil && uninstallRegular(path) && slices.Contains([]string{"hermes", "hermes-go", "hermes-agent-go"}, filepath.Base(path)) {
			if d := filepath.Dir(path); d == filepath.Join(l.dir, "bin") || d == filepath.Join(l.base, ".local", "bin") {
				l.executable = path
				if !uninstallExists(l.project) {
					l.steward = "standalone"
					l.installed = true
				}
			}
		}
	}
	for _, name := range []string{"hermes-agent/apps/desktop/dist", "hermes-agent/apps/desktop/release", "hermes-agent/apps/desktop/node_modules", "desktop-build-stamp.json"} {
		path := filepath.Join(l.dir, name)
		if uninstallExists(path) {
			l.gui = append(l.gui, path)
		}
	}
	return l, nil
}

func (l uninstallLayout) hasGUI() bool {
	return len(l.gui)+len(l.packaged) > 0 || uninstallExists(l.desktop) || uninstallExists(l.record)
}
func (l uninstallLayout) removable() bool { return l.steward == "git" || l.steward == "standalone" }
func (l uninstallLayout) guiSummary() string {
	return jsonDumpsASCII(peerObject("hermes_home", l.dir, "agent_installed", l.installed, "gui_installed", l.hasGUI(), "source_built_artifacts", toAnyList(l.gui), "packaged_app_paths", toAnyList(l.packaged), "userdata_dir", l.desktop, "userdata_exists", uninstallExists(l.desktop), "platform", uninstallPlatform, "steward", l.steward, "code_removal_allowed", l.removable()))
}

func (l uninstallLayout) refusal() string {
	var messages map[string]map[string]string
	_ = json.Unmarshal(uninstallMessages, &messages)
	lookup := messages[uninstallPlatform]
	if lookup == nil {
		lookup = messages["linux"]
	}
	if message := lookup[l.steward]; message != "" {
		return message
	}
	return strings.ReplaceAll(lookup["{steward}"], "{steward}", peerDisplay(l.steward))
}

const removedDataRecord = ".hermes-data-removed"

func (l uninstallLayout) owned() bool {
	if uninstallRegular(filepath.Join(l.dir, removedDataRecord)) {
		return true
	}
	if marker := filepath.Join(l.project, "hermes_cli", "__init__.py"); uninstallRegular(marker) {
		if canonical, err := filepath.EvalSymlinks(marker); err == nil && canonical == marker {
			return true
		}
	}
	if name := filepath.Join(l.dir, "config.yaml"); uninstallRegular(name) {
		if doc, err := config.LoadUser(name); err == nil && doc != nil {
			if _, ok := doc.Get("_config_version"); ok {
				return true
			}
			known := len(doc.Keys) != 0 || filepath.Base(l.dir) == ".hermes" || l.named
			for _, key := range doc.Keys {
				if _, ok := config.Defaults().Get(key); !ok {
					known = false
					break
				}
			}
			if known {
				return true
			}
		}
	}
	if name := filepath.Join(l.dir, "auth.json"); uninstallRegular(name) {
		if b, err := os.ReadFile(name); err == nil {
			v, _ := pyval.FromJSON(bytes.TrimPrefix(b, []byte("\ufeff")))
			obj, _ := v.(*pyval.Map)
			if subMap(obj, "providers") != nil {
				return true
			}
		}
	}
	if name := filepath.Join(l.dir, "state.db"); uninstallRegular(name) {
		u := url.URL{Scheme: "file", Path: name, RawQuery: "mode=ro&immutable=1"}
		if db, err := sql.Open("sqlite", u.String()); err == nil {
			defer db.Close()
			var count int
			err = db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('schema_version','sessions','messages')").Scan(&count)
			if err == nil && count == 3 {
				return true
			}
		}
	}
	return false
}

func (l uninstallLayout) guard() error {
	if _, ok := relUnder(l.base, l.dir); ok || l.dir == string(filepath.Separator) {
		return fmt.Errorf("refusing to remove %s: it is a filesystem root or contains your home folder", l.dir)
	}
	if info, err := os.Lstat(home.Dir()); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove %s: it is a link to %s. Set HERMES_HOME to the real directory to remove it.", home.Dir(), l.dir)
	}
	if exe, err := uninstallExecutable(); err == nil {
		if _, inside := relUnder(l.dir, filepath.Dir(exe)); inside {
			return fmt.Errorf("refusing to remove %s: it is inside the installation directory", l.dir)
		}
	}
	info, err := os.Lstat(l.dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("refusing to remove %s: it is a file, not a Hermes home directory", l.dir)
	}
	if !l.owned() {
		return fmt.Errorf("refusing to remove %s: it has no Hermes config.yaml, state.db or auth.json, so it is not a Hermes home", l.dir)
	}
	return nil
}

type uninstallTarget struct {
	path string
	info os.FileInfo
}
type uninstallPlan struct {
	layout  uninstallLayout
	targets []uninstallTarget
	keep    []string
}

func (p *uninstallPlan) add(path string) error {
	if path == "" {
		return nil
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	parent := filepath.Dir(path)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || parent != resolved {
		return fmt.Errorf("refusing to follow a link under %s", parent)
	}
	for _, prior := range p.targets {
		if _, under := relUnder(path, prior.path); under {
			return nil
		}
	}
	p.targets = append(p.targets, uninstallTarget{path, info})
	return nil
}

// Unknown top-level entries stay in place even in a custom HERMES_HOME.
// In particular, a config file alone cannot authorize erasing an unrelated tree.
var uninstallDataNames = strings.Fields(`
    config.yaml config.yaml.bak .env .op.env auth.json auth.json.lock credentials.json state.db state.db-shm state.db-wal
    SOUL.md USER.md MEMORY.md memories memory sessions logs cron checkpoints plugins mcp mcp-tokens mcp-tokens.json
    backups skills skills-install-state.json skins commands bundles approval-rules.yaml approvals.json
    bws_cache.json bws_cache.enc.json op_cache.json photon-sidecar.json gateway.pid gateway_state.json
    gateway_status.json gateway-status.json gateway.log history history.txt session.db sessions.db
    kanban kanban.db kanban.db-shm kanban.db-wal images audio files downloads attachments browser
    agents pairing messaging cache.db runtime proxy data jobs mcp-oauth active_profile .active_profile
`)

func (p *uninstallPlan) dataEntries(full, includeProfiles bool) error {
	l := p.layout
	entries, err := os.ReadDir(l.dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		target := filepath.Join(l.dir, name)
		switch {
		case name == "hermes-agent" && full && l.steward == "git":
			continue
		case name == "profiles" && includeProfiles && !l.named:
			for _, profile := range l.profiles() {
				if err := p.add(profile); err != nil {
					return err
				}
			}
		case full && slices.Contains([]string{"tools", "cache", "installs", "bin"}, name):
			if err := p.add(target); err != nil {
				return err
			}
		case !slices.Contains(uninstallDataNames, name):
			p.keep = append(p.keep, target)
		case (name == "cron" || name == "runtime") && entry.IsDir():
			children, err := os.ReadDir(target)
			if err != nil {
				return err
			}
			for _, child := range children {
				nested := filepath.Join(target, child.Name())
				if child.Name() == ".tick.lock" || child.Name() == "active_sessions.lock" || child.Name() == "provider-plugins" {
					p.keep = append(p.keep, nested)
					continue
				}
				if err := p.add(nested); err != nil {
					return err
				}
			}
		default:
			if err := p.add(target); err != nil {
				return err
			}
		}
	}
	if !l.named && uninstallExists(l.desktop) {
		return p.addDesktopData()
	}
	return nil
}

func (l uninstallLayout) profiles() []string {
	root := filepath.Join(l.dir, "profiles")
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return nil
	}
	dirs, _ := os.ReadDir(root)
	var profiles []string
	for _, d := range dirs {
		path := filepath.Join(root, d.Name())
		if d.IsDir() && home.NamedProfileIsLive(path) {
			profiles = append(profiles, path)
		}
	}
	return profiles
}

func (p *uninstallPlan) addDesktopData() error {
	l := p.layout
	if _, under := relUnder(l.dir, l.desktop); under {
		return errors.New("desktop data directory must not contain the Hermes home")
	}
	if _, under := relUnder(l.base, l.desktop); under {
		return errors.New("desktop data directory must not contain the user home")
	}
	if !uninstallExists(l.desktop) {
		return nil
	}
	for _, marker := range []string{"Preferences", "Local State", ".hermes-desktop", "Cookies", "Partitions"} {
		if uninstallExists(filepath.Join(l.desktop, marker)) {
			return p.add(l.desktop)
		}
	}
	return errors.New("unrecognized desktop data directory; refusing to remove it")
}

func (p *uninstallPlan) addGUI(data bool) error {
	for _, item := range p.layout.gui {
		if err := p.add(item); err != nil {
			return err
		}
	}
	for _, item := range p.layout.packaged {
		b, err := os.ReadFile(filepath.Join(item, "Contents", "Info.plist"))
		if err != nil || !bytes.Contains(bytes.ToLower(b), []byte("nousresearch")) {
			return errors.New("unverified desktop app identity")
		}
		if err := p.add(item); err != nil {
			return err
		}
	}
	if err := p.add(p.layout.record); err != nil {
		return err
	}
	if data && !p.layout.named {
		return p.addDesktopData()
	}
	return nil
}

func (p *uninstallPlan) code() error {
	l := p.layout
	if l.steward == "git" {
		marker := filepath.Join(l.project, "hermes_cli", "__init__.py")
		if real, err := filepath.EvalSymlinks(marker); err != nil || real != marker || !uninstallRegular(marker) {
			return errors.New("cannot verify the installed Hermes checkout")
		}
		if err := p.add(l.project); err != nil {
			return err
		}
	}
	if err := p.add(l.executable); err != nil {
		return err
	}
	for _, name := range []string{"hermes", "hermes-agent", "node", "npm", "npx"} {
		file := filepath.Join(l.base, ".local", "bin", name)
		if target, err := os.Readlink(file); err == nil {
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(file), target)
			}
			target = filepath.Clean(target)
			_, under := relUnder(target, l.project)
			_, node := relUnder(target, filepath.Join(l.dir, "node"))
			if under || node || target == l.executable {
				if err := p.add(file); err != nil {
					return err
				}
			}
		}
	}
	return p.addGUI(false)
}

// Re-check all target identities before the first mutation and immediately
// before unlinking each one. A changed parent or swapped target aborts the plan.
func (item uninstallTarget) verify() error {
	dir := filepath.Dir(item.path)
	current, err := filepath.EvalSymlinks(dir)
	if err != nil || current != dir {
		return fmt.Errorf("parent directory changed: %s", dir)
	}
	info, err := os.Lstat(item.path)
	if err != nil || !os.SameFile(item.info, info) {
		return fmt.Errorf("target changed after confirmation: %s", item.path)
	}
	return nil
}

func (p *uninstallPlan) apply(dataOnly bool) error {
	l := p.layout
	if err := l.guard(); err != nil {
		return err
	}
	if gateway.ProbeHome(l.dir).Running {
		return errors.New("stop the running gateway before removing Hermes data")
	}
	for _, item := range p.targets {
		if err := item.verify(); err != nil {
			return err
		}
		if filepath.Base(filepath.Dir(item.path)) == "profiles" && gateway.ProbeHome(item.path).Running {
			return errors.New("stop the named profile gateway first")
		}
	}
	for _, lock := range []string{"gateway.lock", ".backup.lock", ".checkpoints.lock", "runtime/active_sessions.lock", "cron/.tick.lock"} {
		path := filepath.Join(l.dir, lock)
		if !uninstallExists(path) {
			continue
		}
		if !uninstallRegular(path) {
			return fmt.Errorf("unsafe lock path: %s", path)
		}
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
			return fmt.Errorf("Hermes home is in use: %s", lock)
		}
	}
	for _, item := range p.targets {
		if err := item.verify(); err != nil {
			return err
		}
		root, err := os.OpenRoot(filepath.Dir(item.path))
		if err != nil {
			return err
		}
		name := filepath.Base(item.path)
		st, err := root.Lstat(name)
		if err == nil && !os.SameFile(item.info, st) {
			err = errors.New("target identity changed")
		}
		if err == nil {
			if st.IsDir() {
				err = root.RemoveAll(name)
			} else {
				err = root.Remove(name)
			}
		}
		root.Close()
		if err != nil {
			return err
		}
	}
	if dataOnly && len(p.targets) > 0 {
		root, err := os.OpenRoot(l.dir)
		if err != nil {
			return err
		}
		defer root.Close()
		if _, err := root.Lstat(removedDataRecord); os.IsNotExist(err) {
			f, err := root.OpenFile(removedDataRecord, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
			if err != nil {
				return err
			}
			_, err = f.WriteString("Hermes removed this home's user data; installed code may remain.\n")
			closeErr := f.Close()
			if err != nil {
				return err
			}
			return closeErr
		}
	}
	return nil
}
