package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/gitprobe"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

const textPreviewLimit = 512 << 10
const textWriteLimit = 8 << 20

func (s *Server) registerFS(mux *http.ServeMux) {
	for _, pattern := range []string{"GET /api/fs/list", "GET /api/fs/default-cwd", "GET /api/fs/git-root", "GET /api/fs/read-text", "GET /api/fs/read-data-url", "GET /api/fs/download", "HEAD /api/fs/download", "POST /api/fs/write-text"} {
		mux.HandleFunc(pattern, s.handleFS)
	}
}

func previewMIME(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if m := previewMetadata.Mime[ext]; m != "" {
		return m
	}
	value, _, _ := mime.ParseMediaType(mime.TypeByExtension(ext))
	if value == "" {
		return "application/octet-stream"
	}
	return value
}
func previewTypePath(requested, path string) string {
	if previewMetadata.Languages[strings.ToLower(filepath.Ext(requested))] != "" || previewMIME(requested) != "application/octet-stream" {
		return requested
	}
	return path
}
func isBinaryPreview(data []byte) bool {
	data = data[:min(4096, len(data))]
	n := 0
	for _, v := range data {
		if v == 0 {
			return true
		}
		if v < 32 && v != 9 && v != 10 && v != 13 {
			n++
		}
	}
	return n*100 > 12*len(data)
}
func previewETag(path string, st os.FileInfo) string {
	v := st.Sys().(*syscall.Stat_t)
	key := fmt.Sprintf("%s\x00%d\x00%d\x00%d\x00%d", path, v.Dev, v.Ino, st.Size(), st.ModTime().UnixNano())
	digest := sha256.Sum256([]byte(key))
	return fmt.Sprintf("\"%x\"", digest[:16])
}

func (s *Server) handleFS(w http.ResponseWriter, r *http.Request) {
	if s.redeemFile(w, r) {
		return
	}
	if !s.requireToken(w, r) {
		return
	}
	fail := func(code int, text string) { writeJSON(w, code, map[string]string{"detail": text}) }
	if s.authRequired || s.host != "" && !IsLoopbackHost(s.host) {
		fail(403, "Local file access requires a loopback dashboard")
		return
	}
	q := r.URL.Query()
	scope, code, problem := resolveDashboardProfile(q.Get("profile"), true)
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	ws := newLocalWorkspace(scope.Home)
	op := filepath.Base(r.URL.Path)
	if op == "default-cwd" {
		writeJSON(w, 200, map[string]any{"cwd": ws.dir, "branch": gitprobe.Branch(ws.dir)})
		return
	}
	raw, sid := q.Get("path"), q.Get("session_id")
	var body struct {
		Path, Content *string
		SessionID     string `json:"session_id"`
	}
	writing := op == "write-text"
	if writing {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 6*textWriteLimit+65536))
		if e := d.Decode(&body); e != nil || d.Decode(new(any)) != io.EOF || body.Path == nil || body.Content == nil {
			fail(422, "Invalid request body")
			return
		}
		if len(*body.Content) > textWriteLimit {
			fail(413, "Content too large")
			return
		}
		raw, sid = *body.Path, body.SessionID
	} else if !q.Has("path") {
		fail(422, "Path is required")
		return
	}
	if sid != "" {
		db, e := store.OpenReadOnly(store.DefaultPath(scope.Home))
		if e != nil {
			fail(404, "Session not found")
			return
		}
		row, ok, e := db.LookupSession(sid)
		db.Close()
		if !ok || e != nil {
			fail(404, "Session not found")
			return
		}
		ws.session = row.CWD
	}
	path, requested, e := ws.resolve(raw, writing)
	if e != nil {
		if errors.Is(e, errWorkspaceAccess) {
			fail(403, e.Error())
		} else {
			fail(400, e.Error())
		}
		return
	}
	if op == "git-root" {
		p := path
		if st, e := os.Stat(p); e == nil && !st.IsDir() {
			p = filepath.Dir(p)
		}
		var root any
		for i := 0; i < 50 && p != "/"; i++ {
			if !ws.allows(p) {
				break
			}
			if _, e := os.Stat(filepath.Join(p, ".git")); e == nil {
				root = p
				break
			}
			p = filepath.Dir(p)
		}
		writeJSON(w, 200, map[string]any{"root": root})
		return
	}
	if op == "list" {
		ws.list(w, path)
		return
	}
	dir, e := openPreviewDir(filepath.Dir(path))
	if e != nil {
		if errors.Is(e, os.ErrPermission) || errors.Is(e, errWorkspaceAccess) {
			fail(403, errWorkspaceAccess.Error())
		} else if writing {
			fail(400, "Parent directory does not exist")
		} else {
			fail(404, "File not found")
		}
		return
	}
	defer dir.Close()
	name := filepath.Base(path)
	st, e := dir.Lstat(name)
	if e != nil && !(writing && errors.Is(e, os.ErrNotExist)) {
		if errors.Is(e, os.ErrNotExist) {
			fail(404, "File not found")
		} else {
			fail(403, "File is not readable")
		}
		return
	}
	mode := os.FileMode(0600)
	if st != nil {
		if st.IsDir() {
			fail(400, "Path points to a directory")
			return
		}
		if !st.Mode().IsRegular() {
			if writing {
				fail(400, "Only regular files can be written")
			} else {
				fail(400, "Only regular files can be read")
			}
			return
		}
		if st.Sys().(*syscall.Stat_t).Nlink != 1 {
			fail(403, errWorkspaceAccess.Error())
			return
		}
		mode = st.Mode()
	}
	if writing {
		// Never replace user startup files, Git metadata or a shell configuration.
		if !managedWritable(path) {
			fail(403, errWorkspaceAccess.Error())
			return
		}
		if err := replacePreviewFile(dir, name, *body.Content, mode); err != nil {
			fail(403, "File is not writable")
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "path": path, "byteSize": len(*body.Content)})
		return
	}
	file, e := dir.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		fail(403, "File is not readable")
		return
	}
	defer file.Close()
	current, e := file.Stat()
	if e != nil || !os.SameFile(st, current) || !current.Mode().IsRegular() {
		fail(409, "File changed")
		return
	}
	st = current
	if op == "download" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		w.Header().Set("Content-Type", previewMIME(path))
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, name, st.ModTime(), file)
		return
	}
	limit := int64(textPreviewLimit)
	if op == "read-data-url" {
		limit = 16 << 20
		if st.Size() > limit {
			fail(413, "File too large")
			return
		}
		etag := previewETag(path, st)
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "private, no-cache")
		for _, item := range strings.Split(r.Header.Get("If-None-Match"), ",") {
			if tag := strings.TrimPrefix(strings.TrimSpace(item), "W/"); tag == etag || tag == "*" {
				w.WriteHeader(304)
				return
			}
		}
	} else if st.Size() > 64<<20 {
		fail(413, "File too large")
		return
	}
	data, e := io.ReadAll(io.LimitReader(file, min(st.Size(), limit)))
	if e != nil {
		fail(500, "Could not read file")
		return
	}
	typePath := previewTypePath(requested, path)
	kind := previewMIME(typePath)
	if op == "read-data-url" {
		writeJSON(w, 200, map[string]any{"dataUrl": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data)})
		return
	}
	lang := previewMetadata.Languages[strings.ToLower(filepath.Ext(typePath))]
	if lang == "" {
		lang = "text"
	}
	writeJSON(w, 200, map[string]any{"text": string(data), "path": path, "binary": isBinaryPreview(data), "language": lang, "mimeType": kind, "byteSize": st.Size(), "truncated": st.Size() > limit})
}

func (ws localWorkspace) list(w http.ResponseWriter, path string) {
	type entry struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Dir  bool   `json:"isDirectory"`
	}
	items := []entry{}
	dir, err := openPreviewDir(path)
	if err == nil {
		defer dir.Close()
		f, e := dir.Open(".")
		err = e
		if e == nil {
			defer f.Close()
			var list []os.DirEntry
			list, err = f.ReadDir(-1)
			for _, item := range list {
				name := item.Name()
				child := filepath.Join(path, name)
				if slices.Contains(previewMetadata.Hidden, name) || sensitivePreviewPath(child) {
					continue
				}
				if item.Type()&os.ModeSymlink != 0 {
					if _, _, e = ws.resolve(child, false); e != nil {
						continue
					}
				}
				items = append(items, entry{name, child, item.IsDir()})
			}
		}
	}
	if err != nil {
		code := "read-error"
		switch {
		case errors.Is(err, os.ErrNotExist):
			code = "ENOENT"
		case errors.Is(err, syscall.ENOTDIR):
			code = "ENOTDIR"
		case errors.Is(err, os.ErrPermission), errors.Is(err, errWorkspaceAccess):
			code = "EACCES"
		}
		writeJSON(w, 200, map[string]any{"entries": []entry{}, "error": code})
		return
	}
	slices.SortFunc(items, func(a, b entry) int {
		if a.Dir != b.Dir {
			if a.Dir {
				return -1
			}
			return 1
		}
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.Name, b.Name)
	})
	writeJSON(w, 200, map[string]any{"entries": items})
}
