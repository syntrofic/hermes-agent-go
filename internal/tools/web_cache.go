package tools

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const webStoredChars = 2_000_000
const webIndexFile = "extract-index.json"

var webIndexMu sync.Mutex

type webCacheEntry struct {
	URL         string  `json:"url"`
	File        string  `json:"file"`
	Title       string  `json:"title"`
	Fetched     float64 `json:"fetched_at"`
	ContentHash string  `json:"content_sha256"`
	Final       string  `json:"final_url,omitempty"`
}

var invalidWebSlug = regexp.MustCompile(`[^A-Za-z0-9._-]`)

func webSlug(raw string) string {
	host := strings.ReplaceAll(urlHostname(raw), ":", "_")
	slug := strings.Trim(webCut(invalidWebSlug.ReplaceAllString(host, "-"), 60), "-")
	if slug == "" {
		return "page"
	}
	return slug
}

func webDigest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func (p webProvider) cacheKey(raw, format string) (string, string) {
	if format == "" {
		format = "markdown"
	}
	key := webDigest(raw + "\n" + format + "\n" + p.name)[:16]
	return key, webSlug(raw) + "-" + key + ".cache.md"
}
func (p webProvider) cacheable(raw string) bool {
	if !p.cache {
		return false
	}
	host := strings.Trim(urlHostname(raw), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || !strings.ContainsAny(host, ".:") {
		return false
	}
	for _, pattern := range p.exempt {
		domain := strings.TrimPrefix(strings.Trim(strings.ToLower(strings.TrimSpace(pattern)), "."), "*.")
		if domain != "" && (domain == host || strings.HasSuffix(host, "."+domain)) {
			return false
		}
	}
	return true
}

// The profile root is trusted. All components below it are opened relative
// to live directory handles without following symlinks. Do not read a path
// named by an untrusted index; recompute the expected filename from its key.
func webCacheDir(dir string, create bool) *os.File {
	if dir == "" {
		return nil
	}
	root, err := os.Open(dir)
	if err != nil {
		return nil
	}
	open := func(parent *os.File, name string) *os.File {
		fd, err := unix.Openat(int(parent.Fd()), name, unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil
		}
		return os.NewFile(uintptr(fd), filepath.Join(parent.Name(), name))
	}
	if legacy := open(root, "web_cache"); legacy != nil {
		if entries, _ := legacy.Readdirnames(1); len(entries) > 0 {
			root.Close()
			return legacy
		}
		legacy.Close()
	}
	for _, name := range []string{"cache", "web"} {
		if create {
			_ = unix.Mkdirat(int(root.Fd()), name, 0700)
		}
		next := open(root, name)
		root.Close()
		if next == nil {
			return nil
		}
		root = next
	}
	return root
}
func webRead(dir *os.File, name string, limit int64) ([]byte, bool) {
	if filepath.Base(name) != name {
		return nil, false
	}
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Size > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	return data, err == nil && int64(len(data)) <= limit && utf8.Valid(data)
}
func webWrite(dir *os.File, name string, data []byte) bool {
	if filepath.Base(name) != name {
		return false
	}
	d := int(dir.Fd())
	temp := ".web-" + rand.Text()
	fd, err := unix.Openat(d, temp, unix.O_EXCL|unix.O_CREAT|unix.O_WRONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), temp)
	_, err = f.Write(data)
	closed := f.Close()
	if err != nil || closed != nil || unix.Renameat(d, temp, d, name) != nil {
		_ = unix.Unlinkat(d, temp, 0)
		return false
	}
	return true
}
func webIndex(dir *os.File) map[string]webCacheEntry {
	var index map[string]webCacheEntry
	if body, ok := webRead(dir, webIndexFile, 4<<20); ok {
		if json.Unmarshal([]byte(strings.TrimPrefix(string(body), "\ufeff")), &index) == nil && index != nil {
			return index
		}
	}
	return map[string]webCacheEntry{}
}
func webNormalizeBody(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(text, "\ufeff"), "\r\n", "\n"), "\r", "\n")
}

func (p webProvider) cacheGet(raw, format string) (webPage, string, bool) {
	miss := webPage{}
	if !p.cacheable(raw) {
		return miss, "", false
	}
	dir := webCacheDir(p.dir, false)
	if dir == nil {
		return miss, "", false
	}
	defer dir.Close()
	key, name := p.cacheKey(raw, format)
	webIndexMu.Lock()
	entry, ok := webIndex(dir)[key]
	webIndexMu.Unlock()
	age := float64(time.Now().UnixNano())/1e9 - entry.Fetched
	if !ok || age < 0 || age >= p.ttl.Seconds() || entry.URL != raw || entry.File != filepath.Join(dir.Name(), name) {
		return miss, "", false
	}
	b, ok := webRead(dir, name, 4*webStoredChars)
	if !ok {
		return miss, "", false
	}
	text := webNormalizeBody(string(b))
	if entry.ContentHash != webDigest(text) {
		return miss, "", false
	}
	if entry.Final == "" {
		entry.Final = raw
	}
	return webPage{URL: raw, Title: entry.Title, Content: text}, entry.Final, true
}

func (p webProvider) cachePut(raw, format string, page webPage) {
	if !p.cacheable(raw) || page.Content == "" || page.Error != "" || utf8.RuneCountInString(page.Content) > webStoredChars {
		return
	}
	dir := webCacheDir(p.dir, true)
	if dir == nil {
		return
	}
	defer dir.Close()
	key, name := p.cacheKey(raw, format)
	entry := webCacheEntry{URL: raw, File: filepath.Join(dir.Name(), name), Title: page.Title, Fetched: float64(time.Now().UnixNano()) / 1e9, ContentHash: webDigest(webNormalizeBody(page.Content))}
	if raw != page.URL {
		entry.Final = page.URL
	}
	webIndexMu.Lock()
	defer webIndexMu.Unlock()
	if !webWrite(dir, name, []byte(page.Content)) {
		return
	}
	index := webIndex(dir)
	index[key] = entry
	if len(index) > 500 {
		keys := make([]string, 0, len(index))
		for k := range index {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return index[keys[i]].Fetched > index[keys[j]].Fetched })
		for _, k := range keys[500:] {
			delete(index, k)
		}
	}
	if b, err := json.Marshal(index); err == nil && len(b) <= 4<<20 {
		webWrite(dir, webIndexFile, b)
	}
}

func storeWebText(dir, raw, text string) string {
	root := webCacheDir(dir, true)
	if root == nil {
		return ""
	}
	defer root.Close()
	name := webSlug(raw) + "-" + webDigest(raw)[:10] + ".md"
	if n := utf8.RuneCountInString(text); n > webStoredChars {
		text = webCut(text, webStoredChars) + "\n\n[... stored copy truncated at " + commaInt(webStoredChars) + " chars of " + commaInt(n) + "; re-extract a more specific URL for the rest ...]"
	}
	if !webWrite(root, name, []byte(text)) {
		return ""
	}
	return filepath.Join(root.Name(), name)
}
