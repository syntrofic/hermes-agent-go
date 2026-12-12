package backup

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const manifestName = ".keep-host-profiles.json"
const undoPrefix = "pre-transfer-"
const unfinished = "backups/.transfer-unfinished"

type hostPolicy struct {
	*transfer
	undo                     string
	rels, profiles, original map[string]bool
	created                  []string
	missing                  []entry
	env                      map[string][]byte
	disabled                 map[string][]string
	off                      []string
}

func (h *hostPolicy) skip(rel string) bool {
	p := profileParts(strings.Split(rel, "/"))
	return rel == "shared/nous_auth.json" || strings.HasSuffix(rel, "/shared/nous_auth.json") || rel == "install_id" || rel == manifestName || strings.HasPrefix(rel, "webapp/") || strings.HasSuffix(rel, ".lock") && !in(p[0], "skills plugins") || rel == unfinished || strings.HasPrefix(rel, "backups/"+undoPrefix)
}
func (h *hostPolicy) needsMerge(rel string) bool {
	p := profileParts(strings.Split(rel, "/"))
	return rel == "config.yaml" || rel == ".env" || len(p) == 1 && (p[0] == "auth.json" || h.MessagingOff && p[0] == "config.yaml")
}

func live(root, rel string) ([]byte, error) {
	p, err := safePath(root, rel)
	if err != nil {
		return nil, err
	}
	f, err := openRegular(p)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}
func archiveData(f *zip.File) ([]byte, error) {
	r, e := f.Open()
	if e != nil {
		return nil, e
	}
	defer r.Close()
	return io.ReadAll(r)
}

func (t *transfer) newPolicy() (*hostPolicy, error) {
	h := &hostPolicy{transfer: t, rels: map[string]bool{}, profiles: map[string]bool{}, original: map[string]bool{}, env: map[string][]byte{}, disabled: map[string][]string{}}
	profiles, e := safePath(t.Home, "profiles")
	if e != nil {
		return nil, e
	}
	dirs, _ := os.ReadDir(profiles)
	for _, d := range dirs {
		if d.IsDir() && home.ProfileIDRe.MatchString(d.Name()) && home.NamedProfileIsLive(filepath.Join(profiles, d.Name())) {
			h.original[d.Name()] = true
		}
	}
	var existed []string
	for _, m := range t.members {
		if m.invalid {
			continue
		}
		root := t.Home
		if m.external {
			root = t.UserHome
		}
		p, e := safePath(root, m.rel)
		if e != nil {
			return nil, fmt.Errorf("%s is a linked folder; nothing was restored. Replace the link with a real folder, or import without --keep-host", path.Dir(m.rel))
		}
		if m.external {
			if underDir(t.Home, p) {
				rel, _ := filepath.Rel(t.Home, p)
				h.rels[filepath.ToSlash(rel)] = true
			}
			continue
		}
		h.rels[m.rel] = true
		parts := strings.Split(m.rel, "/")
		if len(parts) >= 3 && parts[0] == "profiles" && !h.skip(m.rel) {
			h.profiles[parts[1]] = true
		}
		if m.rel == manifestName {
			data, err := archiveData(m.file)
			if err != nil || json.Unmarshal(bom(data), &existed) != nil {
				return nil, errors.New("the undo point's profile list is unreadable; nothing was restored")
			}
		}
		if t.MessagingOff && path.Base(m.rel) == ".env" {
			data, err := archiveData(m.file)
			if err != nil {
				return nil, err
			}
			h.env[m.rel] = bom(data)
		}
	}
	// Only a locally-created undo point can request removal of profiles.
	if existed != nil && strings.HasPrefix(filepath.Base(t.source), undoPrefix) {
		backupDir, err := filepath.EvalSymlinks(filepath.Join(t.Home, "backups"))
		if err == nil && filepath.Dir(t.source) == backupDir {
			for _, name := range sortedKeys(h.original) {
				if !slices.Contains(existed, name) && !h.profiles[name] {
					h.created = append(h.created, name)
				}
			}
		}
	}
	fmt.Fprintln(t.Out, "\nKeeping what this host set up (--keep-host):")
	h.summary()
	return h, nil
}

func (h *hostPolicy) summary() {
	raw, e := live(h.Home, "config.yaml")
	cfg, err := parseConfig(raw, "config.yaml")
	if e != nil {
		err = e
	}
	raw, e = live(h.Home, "auth.json")
	auth, authErr := parseAuth(raw)
	if err == nil {
		err = authErr
	}
	if e != nil {
		err = e
	}
	if err != nil {
		fmt.Fprintf(h.Out, "  (this agent's settings could not be read: %v)\n", err)
		return
	}
	var keys []string
	for _, k := range hostConfig {
		if _, ok := cfg[k]; ok {
			keys = append(keys, k)
		}
	}
	names := map[string]bool{}
	raw, _ = live(h.Home, ".env")
	for _, line := range envLines(string(raw)) {
		if k := envName(line); hostKey(k) {
			names[k] = true
		}
	}
	show := func(items []string) string {
		if len(items) == 0 {
			return "(none set here)"
		}
		return strings.Join(items, ", ")
	}
	status := "(not signed in to Nous Portal)"
	if _, ok := sub(auth, "providers")["nous"]; ok {
		status = "its Nous Portal sign-in"
	}
	fmt.Fprintf(h.Out, "  config.yaml: %s\n  .env: %s\n  auth.json: %s\n", show(keys), show(sortedKeys(names)), status)
}

func (h *hostPolicy) begin() error {
	lock, err := backupLock(h.Home)
	if err != nil {
		return err
	}
	defer lock.Close()
	dir, err := safePath(h.Home, "backups")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return err
	}
	files, _, err := collect(h.Home, h.source)
	if err != nil {
		return err
	}
	for _, x := range files {
		if !h.rels[x.rel] && h.replaceable(x.rel) {
			h.missing = append(h.missing, x)
		}
	}
	marker, _ := live(h.Home, unfinished)
	previous := strings.TrimSpace(string(marker))
	if previous != "" && previous != h.source && filepath.Dir(previous) == dir && strings.HasPrefix(filepath.Base(previous), undoPrefix) {
		if st, e := os.Lstat(previous); e == nil && st.Mode().IsRegular() {
			if z, e := zip.OpenReader(previous); e == nil {
				h.undo = previous
				z.Close()
			}
		}
	}
	if h.undo != "" {
		fmt.Fprintln(h.Out, "  An earlier transfer into this agent did not finish; its undo point still applies.")
	} else {
		extra, _ := h.Options.external()
		for _, m := range h.members {
			if !m.external || m.invalid {
				continue
			}
			target, e := safePath(h.UserHome, m.rel)
			if e != nil {
				return e
			}
			if st, e := os.Lstat(target); e == nil && st.Mode().IsRegular() {
				extra = append(extra, entry{target, m.file.Name})
			}
		}
		seen := map[string]bool{}
		for _, x := range extra {
			if !seen[x.rel] {
				files = append(files, x)
				seen[x.rel] = true
			}
		}
		data, err := json.Marshal(sortedKeys(h.original))
		if err != nil {
			return err
		}
		if err = h.publish(h.Home, "backups/"+manifestName, false, bytes.NewReader(data)); err != nil {
			return err
		}
		files = append(files, entry{filepath.Join(dir, manifestName), manifestName})
		var suffix [3]byte
		rand.Read(suffix[:])
		h.undo = filepath.Join(dir, fmt.Sprintf("%s%s-%x.zip", undoPrefix, time.Now().Format("2006-01-02-150405"), suffix))
		if _, _, err := writeArchive(h.undo, files, nil, true); err != nil {
			return fmt.Errorf("could not back up this agent first (the undo point): %w; nothing was restored", err)
		}
	}
	if err := h.publish(h.Home, unfinished, false, strings.NewReader(h.undo)); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(h.Home, unfinished), 0600); err != nil {
		return err
	}
	fmt.Fprintf(h.Out, "Undo point: %s\n  To put this agent back: hermes import %s --force --keep-host\n", h.undo, h.undo)
	return nil
}

func (h *hostPolicy) merge(rel string, src []byte) ([]byte, error) {
	old, err := live(h.Home, rel)
	if err != nil {
		return nil, err
	}
	switch path.Base(rel) {
	case ".env":
		return mergeEnvBytes(src, old)
	case "auth.json":
		return mergeAuth(src, old)
	}
	cfg, err := parseConfig(src, "the backup's config.yaml")
	if err != nil {
		return nil, err
	}
	where := "root"
	if rel == "config.yaml" {
		host, err := parseConfig(old, "this agent's config.yaml")
		if err != nil {
			return nil, err
		}
		for _, key := range hostConfig {
			if v, ok := host[key]; ok {
				cfg[key] = v
			} else {
				delete(cfg, key)
			}
		}
	} else {
		where = "profile " + path.Base(path.Dir(rel))
	}
	if h.MessagingOff {
		off := switchBotsOff(cfg, string(h.env[path.Join(path.Dir(rel), ".env")]))
		if len(off) > 0 {
			h.disabled[where] = off
			for _, n := range off {
				if !slices.Contains(h.off, n) {
					h.off = append(h.off, n)
				}
			}
		}
	}
	if len(src) == 0 && len(old) == 0 && len(cfg) == 0 {
		return nil, nil
	}
	return RenderConfigDocument(src, cfg)
}

func (h *hostPolicy) replaceable(rel string) bool {
	parts := strings.Split(rel, "/")
	if parts[0] == "profiles" && (len(parts) < 3 || !h.profiles[parts[1]]) {
		return false
	}
	if in(parts[0], "workspace home") || strings.HasPrefix(parts[0], ".") && !in(parts[0], ".env .op.env .anthropic_oauth.json .hermes_history") {
		return false
	}
	p := profileParts(parts)
	if in(p[0], "logs state runtime .local spawn-ledger.json channel_directory.json gateway-starts.log plugin-update-checks") {
		return false
	}
	if in(strings.Join(p, "/"), "cron/ticker_last_success cron/ticker_heartbeat") {
		return false
	}
	return !in(rel, "config.yaml .env auth.json") && !(len(p) == 1 && p[0] == "auth.json") && !strings.HasSuffix(rel, ".db") && !importSkip(rel) && !h.skip(rel)
}
func (h *hostPolicy) clearAbsent(rel string) error {
	if h.rels[rel] {
		return nil
	}
	raw, err := live(h.Home, rel)
	if err != nil {
		return err
	}
	if len(raw) == 0 && !(h.MessagingOff && path.Base(rel) == "config.yaml") {
		return nil
	}
	kept, err := h.merge(rel, nil)
	if err != nil {
		return err
	}
	if kept == nil {
		return nil
	}
	return h.publish(h.Home, rel, false, bytes.NewReader(kept))
}
func (h *hostPolicy) prune() error {
	r, err := os.OpenRoot(h.Home)
	if err != nil {
		return err
	}
	defer r.Close()
	removed := 0
	for _, x := range h.missing {
		if x.source == h.source {
			continue
		}
		if _, err := safePath(h.Home, x.rel); err != nil {
			return err
		}
		st, e := r.Lstat(x.rel)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() {
			return fmt.Errorf("unsafe file %s", x.rel)
		}
		if e = r.Remove(x.rel); e != nil {
			return e
		}
		removed++
		for parent := path.Dir(x.rel); parent != "." && parent != "profiles"; parent = path.Dir(parent) {
			if strings.HasPrefix(parent, "profiles/") && strings.Count(parent, "/") == 1 {
				break
			}
			if e = r.Remove(parent); e != nil {
				break
			}
		}
	}
	if removed > 0 {
		fmt.Fprintf(h.Out, "  Removed %d file(s) the backup does not have.\n", removed)
	}
	return nil
}

func (h *hostPolicy) finish() {
	if len(h.warnings) == 0 {
		targets := []string{"auth.json"}
		for _, name := range sortedKeys(h.profiles) {
			targets = append(targets, "profiles/"+name+"/auth.json")
		}
		targets = append(targets, "config.yaml", ".env")
		for _, rel := range targets {
			if e := h.clearAbsent(rel); e != nil {
				h.warnings = append(h.warnings, fmt.Sprintf("  %s: %v", rel, e))
			}
		}
	}
	if len(h.warnings) == 0 {
		if err := h.prune(); err != nil {
			h.warnings = append(h.warnings, fmt.Sprintf("  removing files the backup does not have: %v", err))
		}
	}
	if len(h.warnings) == 0 && h.MessagingOff {
		for _, name := range sortedKeys(h.profiles) {
			rel := "profiles/" + name + "/config.yaml"
			if err := h.clearAbsent(rel); err != nil {
				h.warnings = append(h.warnings, fmt.Sprintf("  %s: %v", rel, err))
			}
		}
	}
	if len(h.off) > 0 {
		fmt.Fprintf(h.Out, "Messaging switched off: %s\n", strings.Join(h.off, ", "))
		for _, where := range sortedKeys(h.disabled) {
			fmt.Fprintf(h.Out, "  %s: %s (token and settings kept; turn on on the Messaging page)\n", where, strings.Join(h.disabled[where], ", "))
		}
	}
	var left []string
	for _, name := range sortedKeys(h.original) {
		if !h.profiles[name] && !slices.Contains(h.created, name) {
			left = append(left, name)
		}
	}
	if len(left) > 0 {
		fmt.Fprintf(h.Out, "  Left as they are (not in this backup): profile(s) %s\n", strings.Join(left, ", "))
	}
	if len(h.warnings) == 0 {
		for _, name := range h.created {
			// Retire the transferred profile under the private undo directory while
			// still holding the profile lock. Never recursively delete user data.
			src := filepath.Join(h.Home, "profiles", name)
			target := h.undo + "." + name + ".retired"
			if err := os.Rename(src, target); err != nil {
				h.warnings = append(h.warnings, fmt.Sprintf("  profiles/%s: %v", name, err))
				continue
			}
			fmt.Fprintf(h.Out, "  Removed profile %s (the transfer brought it).\n", name)
		}
	}
	if len(h.warnings) > 0 {
		fmt.Fprintf(h.Out, "\n  The restore did not finish. To put this agent back: hermes import %s --force --keep-host\n", h.undo)
		return
	}
	_ = os.Remove(filepath.Join(h.Home, unfinished))
	pruneZip(filepath.Join(h.Home, "backups"), undoPrefix, filepath.Base(h.undo), 3)
}
