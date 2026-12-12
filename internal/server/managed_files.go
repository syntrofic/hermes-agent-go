package server

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const managedMaxBytes = 100 << 20

type managedPolicy struct {
	localWorkspace
	root   string
	locked bool
}

func getManagedPolicy() (managedPolicy, error) {
	ws := newLocalWorkspace(servingScope().Home)
	def := os.Getenv("HOME")
	configured := strings.TrimSpace(os.Getenv("HERMES_DASHBOARD_FILES_ROOT"))
	if configured != "" {
		def = configured
		if e := os.MkdirAll(def, 0700); e != nil {
			return managedPolicy{}, e
		}
	}
	abs, e := filepath.Abs(def)
	if e != nil {
		return managedPolicy{}, e
	}
	real, e := filepath.EvalSymlinks(abs)
	if e != nil {
		return managedPolicy{}, e
	}
	if configured != "" {
		ws.dir = real
	}
	return managedPolicy{ws, real, configured != ""}, nil
}

func (p managedPolicy) target(raw string, writing bool) (string, int, string) {
	path := strings.TrimSpace(raw)
	if path == "" || p.locked && (path == "." || path == "/") {
		path = p.root
	}
	if slices.Contains(strings.Split(path, "/"), "..") {
		return "", 400, "Path cannot contain '..'"
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		path = filepath.Join(os.Getenv("HOME"), strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		if !p.locked {
			return "", 400, "Path must be absolute"
		}
		path = filepath.Join(p.root, path)
	}
	dest, _, err := p.resolve(path, true)
	if err != nil {
		if errors.Is(err, errWorkspaceAccess) {
			return "", 403, err.Error()
		}
		return "", 400, err.Error()
	}
	if p.locked && !previewPathAllowed(p.root, dest) {
		return "", 403, "Path outside managed files root"
	}
	if writing && (!managedWritable(dest) || filepath.Clean(path) != dest && p.locked && filepath.IsLocal(raw)) {
		return "", 403, errWorkspaceAccess.Error()
	}
	return dest, 0, ""
}
func managedWritable(path string) bool {
	for _, part := range strings.Split(strings.ToLower(filepath.ToSlash(filepath.Clean(path))), "/") {
		switch part {
		case ".git", ".github", ".config", ".local", ".zshrc", ".zprofile", ".zshenv", ".profile", ".bashrc", ".bash_profile", ".gitconfig", "launchagents", "launchdaemons", "applications", "library":
			return false
		}
	}
	return true
}

func (p managedPolicy) meta(result map[string]any) map[string]any {
	var root any
	if p.locked {
		root = p.root
	}
	result["root"], result["locked_root"], result["can_change_path"] = root, root, !p.locked
	return result
}
func managedEntry(name, path string, st os.FileInfo) map[string]any {
	var size, kind any
	if !st.IsDir() {
		size = st.Size()
		kind = previewMIME(path)
	}
	return map[string]any{"name": name, "path": path, "size": size, "mime_type": kind, "is_directory": st.IsDir(), "mtime": float64(st.ModTime().UnixNano()) / 1e9}
}
func writeFileProblem(w http.ResponseWriter, code int, reason string) {
	writeJSON(w, code, map[string]string{"detail": reason})
}
func (p managedPolicy) listManaged(w http.ResponseWriter, path string) {
	dir, err := openPreviewDir(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeFileProblem(w, 404, "Path not found")
		} else if errors.Is(err, syscall.ENOTDIR) {
			writeFileProblem(w, 400, "Path is not a directory")
		} else {
			writeFileProblem(w, 403, "Directory is not readable")
		}
		return
	}
	defer dir.Close()
	f, e := dir.Open(".")
	if e != nil {
		writeFileProblem(w, 403, "Directory is not readable")
		return
	}
	defer f.Close()
	list, e := f.ReadDir(-1)
	if e != nil {
		writeFileProblem(w, 500, "Could not read directory")
		return
	}
	entries := []map[string]any{}
	for _, de := range list {
		target := filepath.Join(path, de.Name())
		if sensitivePreviewPath(target) {
			continue
		}
		st, e := dir.Lstat(de.Name())
		if e != nil {
			continue
		}
		if st.Mode()&os.ModeSymlink != 0 {
			dest, code, _ := p.target(target, false)
			if code != 0 {
				continue
			}
			st, e = os.Stat(dest)
			if errors.Is(e, os.ErrNotExist) {
				entries = append(entries, map[string]any{"name": de.Name(), "path": target, "is_directory": false, "broken_link": true, "size": nil, "mtime": nil, "mime_type": nil})
				continue
			}
			if e != nil {
				continue
			}
			target = dest
		}
		entries = append(entries, managedEntry(de.Name(), target, st))
	}
	slices.SortStableFunc(entries, func(a, b map[string]any) int {
		if a["is_directory"] != b["is_directory"] {
			if a["is_directory"] == true {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a["name"].(string)), strings.ToLower(b["name"].(string)))
	})
	var parent any
	if path != p.root || !p.locked {
		parent = filepath.Dir(path)
	}
	writeJSON(w, 200, p.meta(map[string]any{"path": path, "parent": parent, "entries": entries}))
}

func managedReader(path string) (*os.File, os.FileInfo, int, string) {
	dir, err := openPreviewDir(filepath.Dir(path))
	if err != nil {
		return nil, nil, 404, "Path not found"
	}
	defer dir.Close()
	name := filepath.Base(path)
	st, e := dir.Lstat(name)
	if e != nil {
		return nil, nil, 404, "Path not found"
	}
	if !st.Mode().IsRegular() {
		return nil, nil, 400, "Path is not a file"
	}
	if st.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, nil, 403, errWorkspaceAccess.Error()
	}
	f, e := dir.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, nil, 403, "File is not readable"
	}
	after, e := f.Stat()
	if e != nil || !os.SameFile(st, after) {
		f.Close()
		return nil, nil, 403, "File ticket target changed"
	}
	return f, after, 0, ""
}

func (p managedPolicy) readManaged(w http.ResponseWriter, r *http.Request, path string) {
	f, st, code, msg := managedReader(path)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return
	}
	defer f.Close()
	name := filepath.Base(path)
	kind := previewMIME(path)
	if r.URL.Path == "/api/files/read" {
		if st.Size() > managedMaxBytes {
			writeFileProblem(w, 413, "File is too large")
			return
		}
		data, e := io.ReadAll(io.LimitReader(f, st.Size()))
		if e != nil {
			writeFileProblem(w, 500, "Could not read file")
			return
		}
		writeJSON(w, 200, p.meta(map[string]any{"name": name, "path": path, "size": st.Size(), "mime_type": kind, "data_url": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)}))
		return
	}
	if r.URL.Path == "/api/files/stream" && !isStreamable(path) {
		writeFileProblem(w, 400, "File is not a supported media type")
		return
	}
	servePinnedFile(w, r, f, st, path, r.URL.Path == "/api/files/stream")
}
func isStreamable(path string) bool {
	return slices.Contains([]string{".avi", ".flac", ".m4a", ".mkv", ".mov", ".mp3", ".mp4", ".ogg", ".opus", ".wav", ".webm"}, strings.ToLower(filepath.Ext(path)))
}
func servePinnedFile(w http.ResponseWriter, r *http.Request, f *os.File, st os.FileInfo, path string, stream bool) {
	name := filepath.Base(path)
	disposition := "attachment"
	if stream {
		disposition = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.Header().Set("Content-Type", previewMIME(path))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, name, st.ModTime(), f)
}

type managedPayload struct {
	Path      *string `json:"path"`
	DataURL   *string `json:"data_url"`
	Overwrite *bool   `json:"overwrite"`
	Recursive bool    `json:"recursive"`
}

func (p managedPolicy) mutateManaged(w http.ResponseWriter, r *http.Request) {
	var payload managedPayload
	op := filepath.Base(r.URL.Path)
	var upload io.Reader
	if op == "upload-stream" {
		r.Body = http.MaxBytesReader(w, r.Body, managedMaxBytes+(2<<20))
		if e := r.ParseMultipartForm(1 << 20); e != nil {
			writeFileProblem(w, 400, "Invalid upload")
			return
		}
		defer r.MultipartForm.RemoveAll()
		part, _, e := r.FormFile("file")
		if e != nil {
			writeFileProblem(w, 422, "file is required")
			return
		}
		defer part.Close()
		upload = part
		path := r.PostFormValue("path")
		payload.Path = &path
		if val := r.PostFormValue("overwrite"); val != "" {
			b, e := strconv.ParseBool(val)
			if e != nil {
				writeFileProblem(w, 422, "Invalid overwrite value")
				return
			}
			payload.Overwrite = &b
		}
	} else {
		limit := int64(65536)
		if op == "upload" {
			limit += int64(base64.StdEncoding.EncodedLen(managedMaxBytes))
		}
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
		if err := d.Decode(&payload); err != nil || d.Decode(new(any)) != io.EOF {
			writeFileProblem(w, 422, "Invalid request body")
			return
		}
	}
	if payload.Path == nil || strings.TrimSpace(*payload.Path) == "" {
		writeFileProblem(w, 422, "path is required")
		return
	}
	path, code, msg := p.target(*payload.Path, true)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return
	}
	if path == p.root || path == "/" || path == p.home || path == p.dir {
		writeFileProblem(w, 400, "Cannot modify the managed files root")
		return
	}
	parent, name := filepath.Dir(path), filepath.Base(path)
	if !p.locked {
		// Destructive writes are local and limited to explicitly selected workspaces.
		wd, _ := os.Getwd()
		if !previewPathAllowed(p.home, path) && !previewPathAllowed(wd, path) && !(p.dir != os.Getenv("HOME") && previewPathAllowed(p.dir, path)) {
			writeFileProblem(w, 403, "Path outside managed files root")
			return
		}
		if wd == path {
			writeFileProblem(w, 400, "Cannot modify the managed files root")
			return
		}
	}
	if op == "upload" {
		if payload.DataURL == nil {
			writeFileProblem(w, 422, "data_url is required")
			return
		}
		header, b64, ok := strings.Cut(*payload.DataURL, ",")
		if !ok || !strings.HasPrefix(header, "data:") {
			writeFileProblem(w, 400, "Upload payload must be a data URL")
			return
		}
		if !strings.Contains(header, ";base64") {
			writeFileProblem(w, 400, "Upload payload must be base64 encoded")
			return
		}
		if len(b64) > base64.StdEncoding.EncodedLen(managedMaxBytes) {
			writeFileProblem(w, 413, "File is too large")
			return
		}
		if strings.ContainsAny(b64, "\r\n") {
			writeFileProblem(w, 400, "Upload payload is not valid base64")
			return
		}
		upload = base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64))
	}
	if r.Method != http.MethodDelete {
		if e := mkdirPreview(parent); e != nil {
			writeFileProblem(w, 403, "Could not create parent directory")
			return
		}
	}
	dir, e := openPreviewDir(parent)
	if e != nil {
		writeFileProblem(w, 404, "Path not found")
		return
	}
	defer dir.Close()
	st, e := dir.Lstat(name)
	if e != nil && !errors.Is(e, os.ErrNotExist) {
		writeFileProblem(w, 403, "Path unavailable")
		return
	}
	if st != nil && !st.IsDir() && !st.Mode().IsRegular() {
		writeFileProblem(w, 403, errWorkspaceAccess.Error())
		return
	}
	if r.Method == http.MethodDelete {
		if st == nil {
			writeFileProblem(w, 404, "Path not found")
			return
		}
		if st.IsDir() && payload.Recursive {
			if !p.locked {
				writeFileProblem(w, 403, "Recursive removal requires a managed files root")
				return
			}
			e = p.removeTree(dir, name)
			if errors.Is(e, errWorkspaceAccess) {
				writeFileProblem(w, 403, e.Error())
				return
			}
		} else {
			e = dir.Remove(name)
		}
		if e != nil {
			writeFileProblem(w, 409, "Could not delete path")
			return
		}
		writeJSON(w, 200, p.meta(map[string]any{"ok": true, "path": path}))
		return
	}
	if op == "mkdir" {
		if st != nil && !st.IsDir() {
			writeFileProblem(w, 409, "A file already exists at that path")
			return
		}
		if st == nil {
			if e = dir.Mkdir(name, 0700); e != nil {
				writeFileProblem(w, 403, "Could not create directory")
				return
			}
		}
	} else {
		overwrite := payload.Overwrite == nil || *payload.Overwrite
		if st != nil && st.IsDir() {
			writeFileProblem(w, 409, "A directory already exists at that path")
			return
		}
		if st != nil && !overwrite {
			writeFileProblem(w, 409, "File already exists")
			return
		}
		if code, msg = commitManagedFile(dir, name, upload, overwrite); code != 0 {
			writeFileProblem(w, code, msg)
			return
		}
	}
	st, e = dir.Lstat(name)
	if e != nil {
		writeFileProblem(w, 500, "Could not stat path")
		return
	}
	writeJSON(w, 200, p.meta(map[string]any{"ok": true, "path": path, "entry": managedEntry(name, path, st)}))
}

func mkdirPreview(path string) error {
	if path == "/" {
		return nil
	}
	if st, e := os.Lstat(path); e == nil {
		if !st.IsDir() {
			return errWorkspaceAccess
		}
		return nil
	}
	if err := mkdirPreview(filepath.Dir(path)); err != nil {
		return err
	}
	parent, e := openPreviewDir(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer parent.Close()
	if e = parent.Mkdir(filepath.Base(path), 0700); errors.Is(e, os.ErrExist) {
		return nil
	}
	return e
}
func commitManagedFile(dir *os.Root, name string, src io.Reader, overwrite bool) (int, string) {
	tmp := ".upload-" + rand.Text()
	f, e := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return 403, "File is not writable"
	}
	defer dir.Remove(tmp)
	n, e := io.Copy(f, io.LimitReader(src, managedMaxBytes+1))
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if n > managedMaxBytes {
		return 413, "File is too large"
	}
	var bad base64.CorruptInputError
	if errors.As(e, &bad) || errors.Is(e, io.ErrUnexpectedEOF) {
		return 400, "Upload payload is not valid base64"
	}
	if e != nil {
		return 500, "Could not write file"
	}
	if overwrite {
		e = dir.Rename(tmp, name)
	} else {
		e = dir.Link(tmp, name)
	}
	if errors.Is(e, os.ErrExist) {
		return 409, "File already exists"
	}
	if e != nil {
		return 500, "Could not write file"
	}
	return 0, ""
}

// Inspect every entry before removing any. Remove exactly the paths checked,
// children first. New entries make a directory non-empty and stop the removal.
func (p managedPolicy) removeTree(dir *os.Root, name string) error {
	type entry struct {
		path string
		info os.FileInfo
	}
	var entries []entry
	err := fs.WalkDir(dir.FS(), name, func(rel string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		path := filepath.Join(dir.Name(), filepath.FromSlash(rel))
		if !managedWritable(path) || sensitivePreviewPath(path) || d.Type()&os.ModeSymlink != 0 {
			return errWorkspaceAccess
		}
		st, err := d.Info()
		if err != nil {
			return err
		}
		if !st.IsDir() && !st.Mode().IsRegular() {
			return errWorkspaceAccess
		}
		entries = append(entries, entry{filepath.FromSlash(rel), st})
		return nil
	})
	if err != nil {
		return err
	}
	for _, item := range slices.Backward(entries) {
		current, err := dir.Lstat(item.path)
		if err != nil {
			return err
		}
		if !os.SameFile(item.info, current) {
			return errWorkspaceAccess
		}
		if err := dir.Remove(item.path); err != nil {
			return err
		}
	}
	return nil
}
