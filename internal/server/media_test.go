package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardImageUpload(t *testing.T) {
	f := newManagedTest(t)
	png := "\x89PNG\r\n\x1a\nsample"
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(png))
	endpoint := "/api/chat/image-upload"
	body := fmt.Sprintf(`{"filename":"../../hello world.jpg","data_url":%q}`, data)
	f.request("POST", endpoint, body, 401, false)
	f.request("POST", endpoint, `{"data_url":"data:image/png;base64,eA=="}`, 400, true)
	f.request("POST", endpoint, strings.Replace(body, "image/png", "text/plain", 1), 400, true)
	w := f.request("POST", endpoint, body, 200, true)
	var img struct {
		Name, Path string
		Bytes      int
		OK         bool
	}
	if e := json.Unmarshal(w.Body.Bytes(), &img); e != nil || !img.OK || !strings.HasSuffix(img.Name, "_hello_world.png") || img.Bytes != len(png) {
		t.Fatal(img, e)
	}
	if img.Path != filepath.Join(f.root, "cache", "images", img.Name) {
		t.Fatal(img.Path)
	}
	if st, e := os.Stat(img.Path); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal(e, st)
	}
	w = f.request("GET", "/api/media?path="+url.QueryEscape(img.Path), "", 200, true)
	var media map[string]string
	if e := json.Unmarshal(w.Body.Bytes(), &media); e != nil || media["data_url"] != data {
		t.Fatal(e, media)
	}
	out := f.file("out.png", png)
	f.request("GET", "/api/media?path="+url.QueryEscape(out), "", 403, true)
	badLink := filepath.Join(f.root, "cache", "images", "link.png")
	if err := os.Symlink(out, badLink); err != nil {
		t.Fatal(err)
	}
	f.request("GET", "/api/media?path="+url.QueryEscape(badLink), "", 403, true)
	profile := filepath.Join(f.root, "profiles", "work")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	w = f.request("POST", endpoint+"?profile=work", body, 200, true)
	if e := json.Unmarshal(w.Body.Bytes(), &img); e != nil || filepath.Dir(img.Path) != filepath.Join(profile, "cache", "images") {
		t.Fatal(e, img)
	}
}

type proxyFixture func(*http.Request) (*http.Response, error)

func (fn proxyFixture) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestDashboardMediaRedirects(t *testing.T) {
	for _, tc := range []struct {
		url, redirect, mime string
		code, calls         int
	}{
		{"file:///tmp/example.png", "", "", 400, 0},
		{"https://fal.media.invalid/a.gif", "", "", 403, 0},
		{"https://fal.media/a.txt", "", "", 415, 0},
		{"https://fal.run/media.png", "https://example.invalid/b.png", "", 403, 1},
		{"https://fal.media/image.png", "/redirect", "", 502, 4},
		{"https://storage.googleapis.com/image", "", "text/html", 415, 1},
		{"https://v3.fal.media/image", "https://fal.media/ok.png", "image/png; charset=binary", 200, 2},
	} {
		t.Run(tc.url, func(t *testing.T) {
			calls := 0
			transport := proxyFixture(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Header.Get(SessionHeaderName) != "" || req.Header.Get("Authorization") != "" {
					t.Error("credential forwarded")
				}
				res := &http.Response{Request: req, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("abc")), StatusCode: 200}
				if tc.redirect != "" && (calls == 1 || tc.redirect == "/redirect") {
					res.StatusCode = 302
					res.Header.Set("Location", tc.redirect)
				}
				res.Header.Set("Content-Type", tc.mime)
				return res, nil
			})
			req := httptest.NewRequest("GET", "/api/media/proxy?url="+url.QueryEscape(tc.url), nil)
			req.Header.Set(SessionHeaderName, "private-test-value")
			w := httptest.NewRecorder()
			proxyImage(w, req, transport)
			if w.Code != tc.code || calls != tc.calls || tc.code == 200 && !strings.Contains(w.Body.String(), "data:image/png;base64,YWJj") {
				t.Fatal(w.Code, calls, w.Body.String())
			}
		})
	}
}
