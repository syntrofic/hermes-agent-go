package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type managedTest struct {
	fsFixture
	server *Server
	dir    string
}

func newManagedTest(t *testing.T) managedTest {
	f := newFSFixture(t)
	s := &Server{token: "test-file-token"}
	f.handler = s.Handler()
	dir := filepath.Join(f.root, "managed")
	t.Setenv("HERMES_DASHBOARD_FILES_ROOT", dir)
	return managedTest{f, s, dir}
}
func (f managedTest) request(method, path, body string, code int, auth bool) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if auth {
		r.Header.Set(SessionHeaderName, "test-file-token")
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != code {
		f.t.Fatalf("%s %s got %d want %d, %.128s", method, path, w.Code, code, w.Body.String())
	}
	return w
}
func (f managedTest) ticket(route, path string) string {
	f.t.Helper()
	w := f.request("POST", "/api/files/ticket", fmt.Sprintf(`{"path":%q,"route":%q}`, path, route), 200, true)
	var res struct{ Ticket string }
	if json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Ticket == "" || w.Header().Get("Cache-Control") != "no-store" {
		f.t.Fatal("missing ticket")
	}
	return res.Ticket
}

func TestManagedFilesMatchOfficial(t *testing.T) {
	f := newManagedTest(t)
	raw, e := os.ReadFile("testdata/managed_files.json")
	if e != nil {
		t.Fatal(e)
	}
	var oracle []map[string]any
	if e = json.Unmarshal(raw, &oracle); e != nil {
		t.Fatal(e)
	}
	for i, op := range [][3]string{
		{"POST", "/api/files/mkdir", `{"path":"sub"}`},
		{"POST", "/api/files/upload", `{"path":"sub/value.txt","data_url":"data:text/plain;base64,SGVsbG8="}`},
		{"GET", "/api/files?path=sub", ""},
		{"GET", "/api/files/read?path=sub/value.txt", ""},
		{"DELETE", "/api/files", `{"path":"sub/value.txt"}`},
	} {
		w := f.request(op[0], op[1], op[2], 200, true)
		var got map[string]any
		if e := json.Unmarshal([]byte(strings.ReplaceAll(w.Body.String(), f.dir, "<root>")), &got); e != nil {
			t.Fatal(e)
		}
		if entry, ok := got["entry"].(map[string]any); ok {
			delete(entry, "mtime")
		}
		if entries, ok := got["entries"].([]any); ok {
			for _, m := range entries {
				delete(m.(map[string]any), "mtime")
			}
		}
		if !reflect.DeepEqual(got, oracle[i]) {
			t.Errorf("%d got %#v want %#v", i, got, oracle[i])
		}
	}
}
func TestManagedUploadStreaming(t *testing.T) {
	f := newManagedTest(t)
	post := func(overwrite string, want int) {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		form.WriteField("path", "sub/item.txt")
		form.WriteField("overwrite", overwrite)
		part, e := form.CreateFormFile("file", "../different.txt")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = part.Write([]byte("abc")); e != nil {
			t.Fatal(e)
		}
		if e = form.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", "/api/files/upload-stream", &b)
		r.Header.Set("Content-Type", form.FormDataContentType())
		r.Header.Set(SessionHeaderName, "test-file-token")
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d %s", w.Code, w.Body.String())
		}
	}
	post("false", 200)
	post("false", 409)
	post("true", 200)
	f.request("POST", "/api/files/upload", `{"path":"sub/item.txt","data_url":"data:text/plain;base64,YQ==!bad"}`, 400, true)
	if w := f.request("GET", "/api/files/download?path=sub/item.txt", "", 200, true); w.Body.String() != "abc" {
		t.Fatalf("download %q", w.Body.String())
	}
	if items, err := os.ReadDir(filepath.Join(f.dir, "sub")); err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	f.request("DELETE", "/api/files", `{"path":"sub"}`, 409, true)
	f.request("DELETE", "/api/files", `{"path":"sub","recursive":true}`, 200, true)
	f.request("DELETE", "/api/files", `{"path":"/","recursive":true}`, 400, true)
}
func TestManagedRootSafety(t *testing.T) {
	f := newManagedTest(t)
	f.request("GET", "/api/files", "", 401, false)
	f.request("GET", "/api/files?path=../else", "", 400, true)
	f.request("GET", "/api/files?path=/etc", "", 403, true)
	original := f.file("outside.txt", "outside")
	if e := os.Symlink(original, filepath.Join(f.dir, "alias")); e != nil {
		t.Fatal(e)
	}
	f.request("GET", "/api/files/read?path=alias", "", 403, true)
	f.request("POST", "/api/files/upload", `{"path":"alias","data_url":"data:text/plain;base64,eA=="}`, 403, true)
	f.request("POST", "/api/files/upload", `{"path":".env","data_url":"data:text/plain;base64,eA=="}`, 403, true)
	f.request("DELETE", "/api/files", `{"path":"alias"}`, 403, true)
	if data, err := os.ReadFile(original); err != nil || string(data) != "outside" {
		t.Fatal(err)
	}
	f.request("GET", "/api/files/download?path=alias&token=test-file-token", "", 401, false)
}
func TestFileTicketGeneration(t *testing.T) {
	f := newManagedTest(t)
	path := f.file("managed/video.mp4", "abc")
	dl := func(token string) string {
		return "/api/fs/download?path=" + url.QueryEscape(path) + "&ticket=" + token
	}
	ticket := f.ticket("download", path)
	f.request("GET", dl(ticket)+"&profile=other", "", 401, false)
	f.request("GET", dl(ticket)+"&path=x", "", 401, false)
	f.request("GET", strings.Replace(dl(ticket), "/api/fs/download", "/api/files/stream", 1), "", 401, false)
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("GET", dl(ticket), nil)
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			if w.Code == 200 && w.Body.String() == "abc" {
				successes.Add(1)
			} else if w.Code != 401 {
				t.Errorf("status %d", w.Code)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 3 {
		t.Fatal(successes.Load())
	}
	expired := f.ticket("download", path)
	grants := f.server.downloads.issued
	record := grants[expired]
	record.expires = time.Now().Add(-time.Second)
	grants[expired] = record
	f.request("GET", dl(expired), "", 401, false)
	changed := f.ticket("download", path)
	tmp := f.file("replacement.mp4", "different")
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	f.request("GET", dl(changed), "", 403, false)
	stream := f.ticket("stream", path)
	endpoint := "/api/files/stream?path=" + url.QueryEscape(path) + "&ticket=" + stream
	for range 4 {
		w := f.request(http.MethodHead, endpoint, "", 200, false)
		if w.Body.Len() != 0 || w.Header().Get("Content-Length") != "9" {
			t.Fatal(w.Header())
		}
	}
	if w := f.request("GET", endpoint, "", 200, false); w.Body.String() != "different" {
		t.Fatal(w.Code)
	}
	f.server.token = "rotated"
	f.request("GET", endpoint, "", 401, false)
}

func TestManagedRootAcrossRoutes(t *testing.T) {
	f := newManagedTest(t)
	outside := f.file("outside/hello.txt", "outside")
	inside := f.file("managed/foo/a.txt", "inside")
	f.file("managed/foo/zzz/.env", "dummy")
	f.request("GET", "/api/fs/read-text?path="+url.QueryEscape(outside), "", 403, true)
	f.request("GET", "/api/fs/read-text?path="+url.QueryEscape(inside), "", 200, true)
	f.request("GET", "/api/git/status?path="+url.QueryEscape(filepath.Dir(outside)), "", 403, true)
	f.request("DELETE", "/api/files", `{"path":"foo","recursive":true}`, 403, true)
	if b, err := os.ReadFile(inside); err != nil || string(b) != "inside" {
		t.Fatalf("changed before preflight %q %v", b, err)
	}
}
