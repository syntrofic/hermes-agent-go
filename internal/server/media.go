package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const mediaBytes = 25 << 20

var mediaTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".svg": "image/svg+xml", ".bmp": "image/bmp", ".ico": "image/x-icon"}
var stemCleanup = regexp.MustCompile(`[^A-Za-z0-9_.-]+`)

func mediaSuffix(b []byte) string {
	if len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP" {
		return ".webp"
	}
	for _, m := range []struct{ sig, ext string }{{"\x89PNG\r\n\x1a\n", ".png"}, {"\xff\xd8\xff", ".jpg"}, {"GIF87a", ".gif"}, {"GIF89a", ".gif"}, {"BM", ".bmp"}} {
		if bytes.HasPrefix(b, []byte(m.sig)) {
			return m.ext
		}
	}
	return ""
}

func (s *Server) registerMedia(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/media", s.handleMedia)
	mux.HandleFunc("GET /api/media/proxy", s.handleMedia)
	mux.HandleFunc("POST /api/chat/image-upload", s.handleMedia)
}
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if s.authRequired || s.host != "" && !IsLoopbackHost(s.host) {
		writeFileProblem(w, 403, "Local file access requires a loopback dashboard")
		return
	}
	switch r.URL.Path {
	case "/api/chat/image-upload":
		uploadDashboardImage(w, r)
	case "/api/media/proxy":
		proxyImage(w, r, imageTransport)
	default:
		raw := r.URL.Query().Get("path")
		if raw == "" {
			writeFileProblem(w, 422, "Path is required")
			return
		}
		h := home.Dir()
		// Uploads are stored under the active profile even when the file
		// browser is locked to a different workspace.
		media := localWorkspace{home: h, dir: h, lockedRoot: h}
		target, _, e := media.resolve(raw, false)
		if e != nil {
			writeFileProblem(w, 403, "Path outside media roots")
			return
		}
		kind := mediaTypes[strings.ToLower(filepath.Ext(target))]
		if kind == "" {
			writeFileProblem(w, 415, "Unsupported media type")
			return
		}
		allowed := false
		for _, name := range []string{"images", "screenshots", "cache"} {
			root := filepath.Join(h, name)
			if st, e := os.Lstat(root); e == nil && st.IsDir() && previewPathAllowed(root, target) {
				allowed = true
				break
			}
		}
		if !allowed {
			writeFileProblem(w, 403, "Path outside media roots")
			return
		}
		f, st, code, msg := managedReader(target)
		if code != 0 {
			if code == 404 || code == 400 {
				code, msg = 404, "File not found"
			}
			writeFileProblem(w, code, msg)
			return
		}
		defer f.Close()
		respondMedia(w, f, kind, st.Size())
	}
}

func uploadDashboardImage(w http.ResponseWriter, r *http.Request) {
	var p struct {
		Data     string `json:"data_url"`
		Filename string `json:"filename"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, int64(base64.StdEncoding.EncodedLen(mediaBytes)+65536)))
	if e := d.Decode(&p); e != nil || d.Decode(new(any)) != io.EOF {
		var limit *http.MaxBytesError
		if errors.As(e, &limit) {
			writeFileProblem(w, 413, "Image is too large; cap is 25 MB")
		} else {
			writeFileProblem(w, 422, "Invalid request body")
		}
		return
	}
	head, enc, ok := strings.Cut(p.Data, ",")
	if !ok || !strings.HasPrefix(head, "data:") {
		writeFileProblem(w, 400, "Upload payload must be a data URL")
		return
	}
	if !strings.Contains(head, ";base64") {
		writeFileProblem(w, 400, "Upload payload must be base64 encoded")
		return
	}
	kind, _, _ := strings.Cut(head[5:], ";")
	b, e := base64.StdEncoding.DecodeString(enc)
	if e != nil || strings.ContainsAny(enc, "\r\n") {
		writeFileProblem(w, 400, "Upload payload is not valid base64")
		return
	}
	if !strings.HasPrefix(strings.ToLower(kind), "image/") {
		writeFileProblem(w, 400, "Upload payload must be an image")
		return
	}
	if len(b) > mediaBytes {
		writeFileProblem(w, 413, "Image is too large; cap is 25 MB")
		return
	}
	ext := mediaSuffix(b)
	if ext == "" {
		writeFileProblem(w, 400, "Unsupported image type")
		return
	}
	scope, code, issue := resolveDashboardProfile(r.URL.Query().Get("profile"), true)
	if code != 0 {
		writeJSON(w, code, issue)
		return
	}
	real, e := filepath.EvalSymlinks(scope.Home)
	if e != nil {
		writeFileProblem(w, 404, "Profile was deleted during upload")
		return
	}
	dir := filepath.Join(real, "cache", "images")
	if st, e := os.Lstat(filepath.Join(real, "image_cache")); e == nil && st.IsDir() {
		if _, e := os.Lstat(dir); errors.Is(e, os.ErrNotExist) {
			dir = filepath.Join(real, "image_cache")
		}
	}
	if e = mkdirPreview(dir); e != nil {
		writeFileProblem(w, 403, "Image directory is not writable")
		return
	}
	root, e := openPreviewDir(dir)
	if e != nil {
		writeFileProblem(w, 403, "Image directory is not writable")
		return
	}
	defer root.Close()
	name := strings.Trim(filepath.Base(strings.TrimSpace(p.Filename)), ".")
	stem := strings.Trim(stemCleanup.ReplaceAllString(strings.TrimSuffix(name, filepath.Ext(name)), "_"), "._-")
	if stem == "" {
		stem = "pasted-image"
	}
	var nonce [4]byte
	rand.Read(nonce[:])
	name = fmt.Sprintf("dashboard_%s_%x_%s%s", time.Now().Format("20060102_150405"), nonce, stem[:min(len(stem), 144)], ext)
	code, msg := commitManagedFile(root, name, bytes.NewReader(b), false)
	if code != 0 {
		writeFileProblem(w, code, msg)
		return
	}
	before, e1 := root.Stat(".")
	after, e2 := os.Stat(dir)
	if e1 != nil || e2 != nil || !os.SameFile(before, after) || home.NamedProfileDeleteIncomplete(real) {
		_ = root.Remove(name)
		writeFileProblem(w, 404, "Profile was deleted during upload")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "path": filepath.Join(dir, name), "name": name, "mime_type": kind, "bytes": len(b)})
}
func respondMedia(w http.ResponseWriter, src io.Reader, kind string, size int64) {
	if size > mediaBytes {
		writeFileProblem(w, 413, "File too large")
		return
	}
	b, e := io.ReadAll(io.LimitReader(src, mediaBytes+1))
	if e != nil {
		writeFileProblem(w, 502, "Image fetch failed")
		return
	}
	if len(b) > mediaBytes {
		writeFileProblem(w, 413, "File too large")
		return
	}
	writeJSON(w, 200, map[string]any{"data_url": "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)})
}

func mediaHost(u *url.URL) bool {
	if u == nil || u.User != nil || u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if u.Port() != "" && u.Port() != "443" && u.Port() != "80" {
		return false
	}
	return host == "storage.googleapis.com" || host == "fal.media" || host == "fal.run" || strings.HasSuffix(host, ".fal.media") || strings.HasSuffix(host, ".fal.run")
}

var imageTransport = &http.Transport{
	DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
		if e != nil {
			return nil, e
		}
		var dial net.Dialer
		for _, addr := range ips {
			ip := addr.IP
			if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			if c, e := dial.DialContext(ctx, network, net.JoinHostPort(ip.String(), port)); e == nil {
				return c, nil
			}
		}
		return nil, errors.New("image host unavailable")
	},
	IdleConnTimeout: 30 * time.Second,
}

func proxyImage(w http.ResponseWriter, r *http.Request, transport http.RoundTripper) {
	u, e := url.Parse(strings.TrimSpace(r.URL.Query().Get("url")))
	if e != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" {
		writeFileProblem(w, 400, "A remote image URL is required")
		return
	}
	if !mediaHost(u) {
		writeFileProblem(w, 403, "Image host not allowed")
		return
	}
	if ext := strings.ToLower(filepath.Ext(u.Path)); ext != "" && mediaTypes[ext] == "" {
		writeFileProblem(w, 415, "Unsupported media type")
		return
	}
	var refused bool
	client := http.Client{Timeout: 20 * time.Second, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return http.ErrUseLastResponse
		}
		if !mediaHost(req.URL) {
			refused = true
			return errors.New("redirect refused")
		}
		return nil
	}}
	req, e := http.NewRequestWithContext(r.Context(), "GET", u.String(), nil)
	if e != nil {
		writeFileProblem(w, 400, "A remote image URL is required")
		return
	}
	res, e := client.Do(req)
	if refused {
		writeFileProblem(w, 403, "Image redirect host not allowed")
		return
	}
	if e != nil {
		writeFileProblem(w, 502, "Image fetch failed")
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		writeFileProblem(w, 502, fmt.Sprintf("Image fetch returned HTTP %d", res.StatusCode))
		return
	}
	typ, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	typ = strings.ToLower(strings.TrimSpace(typ))
	for _, v := range mediaTypes {
		if v == typ {
			respondMedia(w, res.Body, typ, res.ContentLength)
			return
		}
	}
	writeFileProblem(w, 415, "Unsupported media type")
}
