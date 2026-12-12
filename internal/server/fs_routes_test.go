package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type fsFixture struct {
	t       *testing.T
	root    string
	handler http.Handler
}

func newFSFixture(t *testing.T) fsFixture {
	t.Helper()
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("TERMINAL_CWD", root)
	return fsFixture{t, root, (&Server{token: "fs-test-only"}).Handler()}
}
func (f fsFixture) file(name, text string) string {
	f.t.Helper()
	path := filepath.Join(f.root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0640); err != nil {
		f.t.Fatal(err)
	}
	return path
}
func (f fsFixture) call(method, op, path, content string, want int, headers ...string) *httptest.ResponseRecorder {
	f.t.Helper()
	endpoint := "/api/fs/" + op + "?path=" + url.QueryEscape(path)
	var body bytes.Buffer
	if method == "POST" {
		_ = json.NewEncoder(&body).Encode(map[string]string{"path": path, "content": content})
	}
	req := httptest.NewRequest(method, endpoint, &body)
	if want != 401 {
		req.Header.Set(SessionHeaderName, "fs-test-only")
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Code != want {
		detail := w.Body.String()
		f.t.Fatalf("%s %s %q got %d want %d %.160s", method, op, path, w.Code, want, detail)
	}
	return w
}
func TestFSPreviewMatchOfficial(t *testing.T) {
	f := newFSFixture(t)
	raw, e := os.ReadFile("testdata/fs_preview.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases map[string]map[string]any
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for name, want := range cases {
		path := f.file(name, want["text"].(string))
		want["path"] = path
		for _, key := range []string{path, (&url.URL{Scheme: "file", Path: path}).String(), strings.ReplaceAll(path, " ", "%20")} {
			w := f.call("GET", "read-text", key, "", 200)
			var got map[string]any
			if e := json.Unmarshal(w.Body.Bytes(), &got); e != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: %v got %#v want %#v", name, e, got, want)
			}
		}
	}
}
func TestFSTextWrite(t *testing.T) {
	f := newFSFixture(t)
	path := f.file("a b.txt", "previous")
	f.call("POST", "write-text", path, "中文", 401)
	if b, _ := os.ReadFile(path); string(b) != "previous" {
		t.Fatal("unauthorized write")
	}
	w := f.call("POST", "write-text", path, "中文", 200)
	if !strings.Contains(w.Body.String(), `"byteSize":6`) {
		t.Fatal(w.Body.String())
	}
	if b, _ := os.ReadFile(path); string(b) != "中文" {
		t.Fatal("text mismatch")
	}
	if st, e := os.Stat(path); e != nil || st.Mode().Perm() != 0640 {
		t.Fatal(st, e)
	}
	f.call("POST", "write-text", filepath.Join(f.root, "another.md"), "new", 200)
	f.call("POST", "write-text", filepath.Join(f.root, "missing", "x"), "new", 400)
	f.call("POST", "write-text", f.root, "", 400)
	f.call("POST", "write-text", path, strings.Repeat("x", textWriteLimit+1), 413)
	huge := f.file("large.txt", strings.Repeat("z", textPreviewLimit+5))
	w = f.call("GET", "read-text", huge, "", 200)
	var preview struct {
		Text      string
		Truncated bool
	}
	if json.Unmarshal(w.Body.Bytes(), &preview) != nil || !preview.Truncated || len(preview.Text) != textPreviewLimit {
		t.Fatal("truncation")
	}
	if err := os.Truncate(huge, 64<<20+1); err != nil {
		t.Fatal(err)
	}
	f.call("GET", "read-text", huge, "", 413)
	f.call("GET", "read-data-url", huge, "", 413)
}
func TestFSDownloads(t *testing.T) {
	f := newFSFixture(t)
	path := f.file("report.txt", "content")
	w := f.call("GET", "read-data-url", path, "", 200)
	etag := w.Header().Get("ETag")
	if etag == "" || !strings.Contains(w.Body.String(), "data:text/plain;base64,Y29udGVudA==") {
		t.Fatal(w.Body.String(), etag)
	}
	f.call("GET", "read-data-url", path, "", 304, "If-None-Match", "W/"+etag)
	f.call("GET", "read-data-url", path, "", 304, "If-None-Match", "*")
	f.call("POST", "write-text", path, "more content", 200)
	w = f.call("GET", "read-data-url", path, "", 200, "If-None-Match", etag)
	if w.Header().Get("ETag") == etag {
		t.Fatal("stale ETag")
	}
	w = f.call("HEAD", "download", path, "", 200)
	if w.Body.Len() != 0 || w.Header().Get("Content-Length") != "12" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Header())
	}
	w = f.call("GET", "download", path, "", 206, "Range", "bytes=5-11")
	if w.Body.String() != "content" {
		t.Fatal(w.Body.String())
	}
}
func TestFSListGuard(t *testing.T) {
	f := newFSFixture(t)
	paths := []string{".env.local", "auth.json", "state.db", ".ssh/id"}
	for _, name := range paths {
		path := f.file(name, "private")
		f.call("GET", "read-text", path, "", 403)
		f.call("GET", "download", path, "", 403)
		f.call("POST", "write-text", path, "changed", 403)
	}
	for _, target := range []string{filepath.Join(f.root, "auth.json"), filepath.Join(t.TempDir(), "outside")} {
		path := filepath.Join(f.root, "alias")
		if e := os.Symlink(target, path); e != nil {
			t.Fatal(e)
		}
		f.call("GET", "read-text", path, "", 403)
		f.call("POST", "write-text", path, "new", 403)
		if e := os.Remove(path); e != nil {
			t.Fatal(e)
		}
	}
	f.call("GET", "list", f.root, "", 401)
	f.call("GET", "read-text", "file://another-host/f.txt", "", 400)
	f.call("GET", "read-text", filepath.Join(f.root, "missing"), "", 404)
	f.file(".git/config", "")
	f.file("node_modules/file", "")
	f.file("Z folder/notes", "")
	f.file("b.txt", "")
	f.file("A.txt", "")
	w := f.call("GET", "list", f.root, "", 200)
	var listing struct {
		Entries []struct {
			Name        string
			IsDirectory bool
		}
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(listing.Entries) != "[{Z folder true} {A.txt false} {b.txt false}]" {
		t.Fatal(w.Body.String())
	}
	w = f.call("GET", "git-root", filepath.Join(f.root, "Z folder/notes"), "", 200)
	if !strings.Contains(w.Body.String(), f.root) {
		t.Fatal(w.Body.String())
	}
	w = f.call("GET", "default-cwd", "", "", 200)
	if !strings.Contains(w.Body.String(), f.root) {
		t.Fatal(w.Body.String())
	}
	w = f.call("GET", "list", filepath.Join(f.root, "missing"), "", 200)
	if !strings.Contains(w.Body.String(), "ENOENT") {
		t.Fatal(w.Body.String())
	}
}
