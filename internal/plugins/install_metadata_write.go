package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// WriteInstallMetadata is official _write_install_metadata: atomically replace the
// profile-local plugins/.install-metadata.json sidecar (indent=2, sort_keys, trailing
// newline). Creates the plugins directory when missing.
func WriteInstallMetadata(home string, meta InstallMetadata) error {
	if meta == nil {
		meta = InstallMetadata{}
	}
	path := InstallMetadataPath(home)
	data, err := marshalSortedJSON(meta)
	if err != nil {
		return err
	}
	return durableWrite(path, data)
	// Official _write_install_metadata → atomic_write_text with no mode:
	// a NEW sidecar gets default_new_file_mode() (0666 & ~umask, typically 0644);
	// an EXISTING sidecar keeps mkstemp's 0600 (mode=None + path.exists).
	_, errExists := os.Stat(path)
	if err := durableWrite(path, data); err != nil {
		return err
	}
	if errExists != nil {
		if err := os.Chmod(path, 0o644); err != nil {
			return err
		}
	} else {
		if err := os.Chmod(path, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func marshalSortedJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeSortedJSON(&buf, v, 0); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func writeSortedJSON(buf *bytes.Buffer, v any, indent int) error {
	pad := strings.Repeat("  ", indent)
	inner := strings.Repeat("  ", indent+1)
	switch t := v.(type) {
	case InstallMetadata:
		m := map[string]any{}
		for k, val := range t {
			m[k] = val
		}
		return writeSortedJSON(buf, m, indent)
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		if len(keys) == 0 {
			buf.WriteByte('}')
			return nil
		}
		buf.WriteByte('\n')
		for i, k := range keys {
			buf.WriteString(inner)
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteString(": ")
			if err := writeSortedJSON(buf, t[k], indent+1); err != nil {
				return err
			}
			if i+1 < len(keys) {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(pad)
		buf.WriteByte('}')
		return nil
	case []any:
		buf.WriteByte('[')
		if len(t) == 0 {
			buf.WriteByte(']')
			return nil
		}
		buf.WriteByte('\n')
		for i, item := range t {
			buf.WriteString(inner)
			if err := writeSortedJSON(buf, item, indent+1); err != nil {
				return err
			}
			if i+1 < len(t) {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(pad)
		buf.WriteByte(']')
		return nil
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		buf.Write(b)
		return nil
	}
}

// RequireInstalledPlugin is official _require_installed_plugin without printing: the
// installed plugin directory under home/plugins, or an error whose Error() is the plain
// (markup-stripped) fail message. Bundled-only names fail with downloaded_only unknown text.
func RequireInstalledPlugin(home, name string) (dir string, err error) {
	root := UserPluginsDir(home)
	target, serr := SanitizePluginName(name, root, true)
	if serr != nil {
		link := filepath.Join(root, stringsTrimSlash(name))
		if st, e := os.Lstat(link); e == nil && st.Mode()&os.ModeSymlink != 0 {
			if filepath.Clean(filepath.Dir(link)) == filepath.Clean(root) {
				real, _ := filepath.EvalSymlinks(link)
				return "", fmt.Errorf("%s", PluginOutsideLinkError(name, real))
			}
		}
		return "", serr
	}
	if st, e := os.Stat(target); e == nil && st.IsDir() {
		return target, nil
	}
	if e := FindUser(home, name); e != nil && e.Source != "bundled" && e.Dir != "" {
		return e.Dir, nil
	}
	msg := UnknownPluginMessage(name, true, LeftCoreMovedInstallHint(name))
	return "", fmt.Errorf("%s", stripRich(msg))
}

func stringsTrimSlash(s string) string {
	for len(s) > 0 && (s[0] == '/' || s[0] == '\\') {
		s = s[1:]
	}
	for len(s) > 0 && (s[len(s)-1] == '/' || s[len(s)-1] == '\\') {
		s = s[:len(s)-1]
	}
	return s
}

func stripRich(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '[' {
			j := i + 1
			for j < len(s) && s[j] != ']' {
				j++
			}
			if j < len(s) {
				i = j
				continue
			}
		}
		out = append(out, s[i])
	}
	return string(out)
}
