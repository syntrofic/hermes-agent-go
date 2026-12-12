package webapp

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"
)

// These scripts come from v0.23.6's hermes_cli/web_routers/webapp.py via
// scripts/oracle_webapp.py. Launch links are always at the bound origin.
//
//go:embed launch.js
var launchScript string

//go:embed window.js
var windowScript string

func handoff(w http.ResponseWriter, child bool) {
	script, status := launchScript, "Opening Hermes Webapp…"
	if child {
		script, status = windowScript, "Authorizing this Hermes window…"
	}
	nonce := secret()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>Opening Hermes</title><p id="status">%s</p><script nonce="%s">%s</script>`, status, nonce, script)
}

var inlineScript = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
var hasSource = regexp.MustCompile(`(?i)\bsrc\s*=`)

func scriptPolicy(html []byte) string {
	var sources []string
	for _, m := range inlineScript.FindAllSubmatch(html, -1) {
		if hasSource.Match(m[1]) {
			continue
		}
		sum := sha256.Sum256(bytes.ReplaceAll(m[2], []byte("\r\n"), []byte("\n")))
		sources = append(sources, "'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'")
	}
	return "default-src 'none'; script-src 'self' blob: 'wasm-unsafe-eval' " + strings.Join(sources, " ") + "; script-src-attr 'none'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' data: https://fonts.gstatic.com; connect-src * ws: wss: data: blob:; img-src 'self' data: blob: https: http:; media-src * data: blob:; worker-src 'self' blob:; frame-src 'self' blob: data: https: http:; manifest-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

func (l *Listener) static(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/webapp/launch", "/webapp/window":
		handoff(w, r.URL.Path == "/webapp/window")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" || name == "index.html" {
		if reason := Missing(l.dist); reason != "" {
			http.Error(w, reason, 503)
			return
		}
		l.index(w, r)
		return
	}
	if !fs.ValidPath(name) || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, ".") || strings.Contains(name, "/.") {
		http.NotFound(w, r)
		return
	}
	// Only the renderer's published static trees and top-level icons. Neither
	// browser credentials nor build receipts can be read via a static route.
	tree, _, nested := strings.Cut(name, "/")
	switch tree {
	case "assets", "ds-assets", "emojibase", "fonts", "hermes-frames":
		if !nested {
			http.NotFound(w, r)
			return
		}
	default:
		switch path.Ext(name) {
		case ".png", ".ico", ".svg", ".webmanifest":
			if nested {
				http.NotFound(w, r)
				return
			}
		default:
			http.NotFound(w, r)
			return
		}
	}
	file, err := os.OpenInRoot(l.dist, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil || !st.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if tree == "assets" {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	http.ServeContent(w, r, name, st.ModTime(), file)
}

func (l *Listener) index(w http.ResponseWriter, r *http.Request) {
	file, err := os.OpenInRoot(l.dist, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (4<<20)+1))
	if err != nil || len(data) > 4<<20 || !bytes.Contains(data, []byte("</head>")) {
		http.Error(w, "invalid Webapp renderer", 503)
		return
	}
	profile, _ := json.Marshal(l.profile)
	script := `<script>window.__HERMES_DASHBOARD_EMBEDDED_CHAT__=true;window.__HERMES_BASE_PATH__="";window.__HERMES_AUTH_REQUIRED__=false;window.__HERMES_INITIAL_PROFILE__="";window.__HERMES_UI_SURFACE__="webapp";window.__HERMES_DASHBOARD_PROFILE__=` + string(profile) + `;</script>`
	data = bytes.Replace(data, []byte("</head>"), []byte(script+"</head>"), 1)
	w.Header().Set("Content-Security-Policy", scriptPolicy(data))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(data)
}
