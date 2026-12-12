package server

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

//go:embed fs_metadata.json
var previewMetadataJSON []byte
var previewMetadata struct {
	Languages, Mime   map[string]string
	Hidden, Sensitive []string
	Sequences         [][]string
}

func init() {
	if err := json.Unmarshal(previewMetadataJSON, &previewMetadata); err != nil {
		panic(err)
	}
}

type localWorkspace struct{ home, dir, session, lockedRoot string }

func newLocalWorkspace(profile string) localWorkspace {
	ws := localWorkspace{home: profile, dir: os.Getenv("HOME")}
	if root := strings.TrimSpace(os.Getenv("HERMES_DASHBOARD_FILES_ROOT")); root != "" {
		abs, err := filepath.Abs(root)
		if err != nil {
			ws.lockedRoot, ws.dir = root, ""
			return ws
		}
		if real, e := filepath.EvalSymlinks(abs); e == nil {
			abs = real
		}
		ws.lockedRoot, ws.dir = abs, abs
		return ws
	}
	configured := ""
	if cfg, err := config.LoadUser(filepath.Join(profile, "config.yaml")); err == nil && cfg != nil {
		if terminal, ok := cfg.M["terminal"].(*pyval.Map); ok {
			configured, _ = terminal.M["cwd"].(string)
		}
	}
	for _, raw := range []string{configured, os.Getenv("TERMINAL_CWD")} {
		val := strings.TrimSpace(raw)
		if val == "" || val == "." || val == "auto" || val == "cwd" {
			continue
		}
		if strings.HasPrefix(val, "~/") {
			val = filepath.Join(os.Getenv("HOME"), val[2:])
		}
		full, e := filepath.Abs(val)
		if e != nil {
			continue
		}
		if real, e := filepath.EvalSymlinks(full); e == nil {
			if st, e := os.Stat(real); e == nil && st.IsDir() {
				ws.dir = real
				break
			}
		}
	}
	return ws
}
func sensitivePreviewPath(path string) bool {
	normal := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	parts := strings.Split(normal, "/")
	for _, name := range parts {
		if name == ".env" || name == ".envrc" || strings.HasPrefix(name, ".env.") || slices.Contains(previewMetadata.Sensitive, name) {
			return true
		}
		switch name {
		case ".codex", ".git-credentials", ".gnupg", ".password-store", "login.keychain-db", "state.db", "state.db-wal", "state.db-shm", "backend_migration", "backend_migration.json", ".netrc", "id_rsa", "id_ed25519", "cookies.sqlite", "login data", "cookies", "keychains", "secrets.yaml", "credentials.json":
			return true
		}
	}
	for _, seq := range previewMetadata.Sequences {
		for i := 0; i+len(seq) <= len(parts); i++ {
			if slices.Equal(parts[i:i+len(seq)], seq) {
				return true
			}
		}
	}
	return false
}
func previewPathAllowed(root, path string) bool {
	if root == "" || !filepath.IsAbs(root) {
		return false
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real == "/" {
		return false
	}
	rel, e := filepath.Rel(real, path)
	return e == nil && filepath.IsLocal(rel)
}
func (ws localWorkspace) allows(path string) bool {
	if sensitivePreviewPath(path) {
		return false
	}
	if ws.lockedRoot != "" {
		return previewPathAllowed(ws.lockedRoot, path)
	}
	if previewPathAllowed(ws.home, path) {
		return true
	}
	if previewPathAllowed(os.Getenv("HOME"), path) || previewPathAllowed(ws.dir, path) || previewPathAllowed(ws.session, path) {
		return true
	}
	wd, _ := os.Getwd()
	return previewPathAllowed(wd, path)
}

var errWorkspaceAccess = errors.New("Access to sensitive files is not allowed")
var errWorkspacePath = errors.New("Invalid path")

func (ws localWorkspace) resolve(raw string, writing bool) (string, string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", "", errors.New("Path is required")
	}
	if strings.ContainsRune(path, 0) || strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return "", "", errWorkspacePath
	}
	fromURL := strings.HasPrefix(strings.ToLower(path), "file:")
	if fromURL {
		u, err := url.Parse(path)
		if err != nil || u.Host != "" && !strings.EqualFold(u.Host, "localhost") || u.User != nil || u.Opaque != "" || !filepath.IsAbs(u.Path) || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
			return "", "", errWorkspacePath
		}
		path = u.Path
	}
	if strings.HasPrefix(path, "~/") || path == "~" {
		path = filepath.Join(os.Getenv("HOME"), strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	if !filepath.IsAbs(path) && ws.session != "" {
		path = filepath.Join(ws.session, path)
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", "", errWorkspacePath
	}
	if !fromURL && !writing {
		if _, err = os.Lstat(path); errors.Is(err, os.ErrNotExist) && strings.Contains(path, "%") {
			if decoded, e := url.PathUnescape(path); e == nil && !strings.ContainsRune(decoded, 0) {
				if _, e := os.Lstat(decoded); e == nil {
					path = filepath.Clean(decoded)
				}
			}
		}
	}
	if sensitivePreviewPath(path) {
		return "", "", errWorkspaceAccess
	}
	requested := path
	// Check every link in a path, including intermediate targets. The file
	// is opened later through pinned, no-follow directory descriptors.
	for hops := 0; ; hops++ {
		if hops >= 40 {
			return "", "", errWorkspacePath
		}
		current := "/"
		parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
		link := false
		for i, part := range parts {
			current = filepath.Join(current, part)
			info, e := os.Lstat(current)
			if e != nil {
				break
			}
			if info.Mode()&os.ModeSymlink == 0 {
				continue
			}
			target, e := os.Readlink(current)
			if e != nil {
				return "", "", errWorkspacePath
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(current), target)
			}
			path = filepath.Join(target, filepath.Join(parts[i+1:]...))
			if sensitivePreviewPath(path) {
				return "", "", errWorkspaceAccess
			}
			link = true
			break
		}
		if !link {
			break
		}
	}
	if !ws.allows(path) {
		return "", "", errWorkspaceAccess
	}
	return path, requested, nil
}

func openPreviewDir(path string) (*os.Root, error) {
	cur, err := os.OpenRoot("/")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" {
			continue
		}
		st, e := cur.Lstat(part)
		if e != nil {
			cur.Close()
			return nil, e
		}
		if st.Mode()&os.ModeSymlink != 0 {
			cur.Close()
			return nil, errWorkspaceAccess
		}
		if !st.IsDir() {
			cur.Close()
			return nil, syscall.ENOTDIR
		}
		child, e := cur.OpenRoot(part)
		if e == nil {
			after, statErr := child.Stat(".")
			if statErr != nil || !os.SameFile(after, st) {
				child.Close()
				cur.Close()
				return nil, errWorkspaceAccess
			}
		}
		cur.Close()
		if e != nil {
			return nil, e
		}
		cur = child
	}
	return cur, nil
}

func replacePreviewFile(dir *os.Root, name string, content string, perm os.FileMode) error {
	tmp := ".hermes-write-" + rand.Text()
	f, e := dir.OpenFile(tmp, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if e != nil {
		return e
	}
	defer dir.Remove(tmp)
	if _, e = f.WriteString(content); e == nil {
		e = f.Chmod(perm.Perm())
	}
	if e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	return dir.Rename(tmp, name)
}
