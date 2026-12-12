package profiledesc

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

// ReadInfo only decodes the requested profile's metadata. Typed YAML values
// used as dates or identifiers round-trip as JSON in the UI.
func ReadInfo(dir string) map[string]any {
	file := filepath.Join(dir, "profile.yaml")
	if safePath(file) {
		if data, e := os.ReadFile(file); e == nil {
			var record map[string]any
			if yaml.Unmarshal(data, &record) == nil && record != nil {
				return record
			}
		}
	}
	return map[string]any{}
}
func Revisions(meta map[string]any) map[string]int {
	raw, _ := meta["_ui_meta_revisions"].(map[string]any)
	rev := map[string]int{}
	for k, v := range raw {
		if n, ok := v.(int); ok {
			rev[k] = max(0, n)
		}
	}
	return rev
}

func safeWrite(file string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(file)
	if st, e := os.Lstat(dir); e != nil || !st.IsDir() || !safePath(file) {
		return errors.New("unsafe profile file")
	}
	if prev, e := os.Lstat(file); e == nil {
		mode = prev.Mode().Perm()
	}
	tmp, e := os.CreateTemp(dir, ".edit-*")
	if e != nil {
		return e
	}
	defer os.Remove(tmp.Name())
	if _, e = tmp.Write(data); e == nil {
		e = tmp.Chmod(mode)
	}
	if e == nil {
		e = tmp.Sync()
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return os.Rename(tmp.Name(), file)
}

func SaveSoul(dir, soul string) error {
	return safeWrite(filepath.Join(dir, "SOUL.md"), []byte(soul), 0644)
}

// ConfigureUI atomically compares all supplied key revisions under one lock.
// Deleted keys retain a tombstone revision, preventing stale recreation.
func ConfigureUI(dir string, changes map[string]any, expected any, applied map[string]any) {
	applied["ui_meta"] = false
	data, e := json.Marshal(changes)
	if e != nil {
		return
	}
	decoded, e := pyval.FromJSON(data)
	if e != nil || len(pyval.JSONDumps(decoded)) > 65536 {
		return
	}
	wants, ok := expected.(map[string]any)
	if expected != nil && !ok {
		return
	}
	writeLock.Lock()
	defer writeLock.Unlock()
	file := filepath.Join(dir, "profile.yaml")
	if !safePath(file) {
		return
	}
	lock, e := os.Open(dir)
	if e != nil {
		return
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	meta := ReadInfo(dir)
	rev := Revisions(meta)
	current, _ := meta["ui_meta"].(map[string]any)
	if current == nil {
		current = map[string]any{}
	}
	conflicts := map[string]any{}
	touched := map[string]int{}
	for key := range changes {
		touched[key] = rev[key]
		if expected == nil {
			continue
		}
		wanted, ok := wants[key].(float64)
		if n, isInt := wants[key].(int); isInt {
			wanted, ok = float64(n), true
		}
		if n, isJSON := wants[key].(json.Number); isJSON {
			x, e := n.Int64()
			wanted, ok = float64(x), e == nil
		}
		if !ok || wanted < 0 || wanted != math.Trunc(wanted) || wanted != float64(rev[key]) {
			conflicts[key] = map[string]any{"expected": wants[key], "actual": rev[key]}
		}
	}
	if len(conflicts) > 0 {
		applied["ui_meta_conflicts"] = conflicts
		applied["ui_meta_revisions"] = touched
		return
	}
	for k, v := range changes {
		if v == nil {
			delete(current, k)
		} else {
			current[k] = v
		}
		rev[k]++
		touched[k] = rev[k]
	}
	toValue := func(v any) (any, error) {
		b, e := json.Marshal(v)
		if e != nil {
			return nil, e
		}
		return pyval.FromJSON(b)
	}
	value, e := toValue(current)
	if e != nil {
		return
	}
	revisions, e := toValue(rev)
	if e != nil {
		return
	}
	e = config.WriteConfigKeys(file, config.KV{Key: "ui_meta", Value: value, Delete: len(current) == 0}, config.KV{Key: "_ui_meta_revisions", Value: revisions})
	if e == nil {
		applied["ui_meta"] = true
		applied["ui_meta_revisions"] = touched
	}
}

var avatars = []struct{ Ext, Mime string }{{"png", "image/png"}, {"jpg", "image/jpeg"}, {"webp", "image/webp"}}

func ReadAvatar(dir string) (string, []byte, error) {
	assets := filepath.Join(dir, "assets")
	if st, e := os.Lstat(assets); e != nil || !st.IsDir() {
		return "", nil, nil
	}
	for _, item := range avatars {
		path := filepath.Join(assets, "avatar."+item.Ext)
		if st, e := os.Lstat(path); e == nil && st.Mode().IsRegular() {
			if st.Size() > 2_000_000 {
				return "", nil, errors.New("asset too large")
			}
			data, e := os.ReadFile(path)
			return item.Mime, data, e
		}
	}
	return "", nil, nil
}

func AvatarExt(blob []byte) string {
	switch {
	case len(blob) >= 8 && string(blob[:8]) == "\x89PNG\r\n\x1a\n":
		return "png"
	case len(blob) >= 3 && string(blob[:3]) == "\xff\xd8\xff":
		return "jpg"
	case len(blob) >= 12 && string(blob[:4]) == "RIFF" && string(blob[8:12]) == "WEBP":
		return "webp"
	}
	return ""
}

func SaveAvatar(dir string, blob []byte) (int, error) {
	writeLock.Lock()
	defer writeLock.Unlock()
	assets := filepath.Join(dir, "assets")
	ext := ""
	if blob != nil {
		ext = AvatarExt(blob)
		if ext == "" || len(blob) > 2_000_000 {
			return 0, errors.New("invalid image")
		}
		if e := os.Mkdir(assets, 0700); e != nil && !os.IsExist(e) {
			return 0, e
		}
	}
	st, e := os.Lstat(assets)
	if os.IsNotExist(e) && blob == nil {
		return 0, nil
	}
	if e != nil || !st.IsDir() {
		return 0, errors.New("invalid asset directory")
	}
	var remove []string
	for _, item := range avatars {
		path := filepath.Join(assets, "avatar."+item.Ext)
		if !safePath(path) {
			return 0, errors.New("unsafe profile asset")
		}
		if item.Ext != ext {
			remove = append(remove, path)
		}
	}
	if blob != nil {
		if e = safeWrite(filepath.Join(assets, "avatar."+ext), blob, 0600); e != nil {
			return 0, e
		}
	}
	removed := 0
	for _, file := range remove {
		if e = os.Remove(file); e == nil {
			removed++
		} else if !os.IsNotExist(e) {
			return removed, e
		}
	}
	return removed, nil
}

func HasAvatar(dir string) bool {
	assets := filepath.Join(dir, "assets")
	if st, e := os.Lstat(assets); e != nil || !st.IsDir() {
		return false
	}
	for _, item := range avatars {
		if st, e := os.Lstat(filepath.Join(assets, "avatar."+item.Ext)); e == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}
