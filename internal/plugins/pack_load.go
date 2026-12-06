package plugins

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const packFetchTimeout = 15 * time.Second

// Test hooks: rewrite https:// URLs onto an httpxtest loopback and/or inject Transport.
var (
	packFetchURLRewrite   func(string) string
	packFetchHTTPTransport http.RoundTripper
)

// SetPackFetchURLRewriteForTest maps an https:// pack URL onto a loopback httpxtest URL.
func SetPackFetchURLRewriteForTest(fn func(string) string) { packFetchURLRewrite = fn }

// SetPackFetchTransportForTest injects a RoundTripper (usually nil outside tests).
func SetPackFetchTransportForTest(rt http.RoundTripper) { packFetchHTTPTransport = rt }

// LoadPack is official load_pack: local file path or https:// URL (via internal/httpx).
// http:// / file:// / ftp:// URLs are refused. HTTPS bodies are capped at MaxPackBytes.
func LoadPack(pathOrURL string) (*PluginPack, error) {
	if strings.HasPrefix(pathOrURL, "https://") {
		return loadPackHTTPS(pathOrURL)
	}
	if err := RefuseNonHTTPSPackURL(pathOrURL); err != nil {
		return nil, err
	}
	path := pathOrURL
	if strings.HasPrefix(path, "~") {
		home, _ := os.UserHomeDir()
		path = filepath.Join(home, strings.TrimPrefix(path[1:], string(os.PathSeparator)))
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return nil, packErrorf("Pack file not found: %s", path)
	}
	if st.Size() > MaxPackBytes {
		return nil, packErrorf("Pack file exceeds the 1 MiB size limit.")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, packErrorf("Pack file not found: %s", path)
	}
	text := string(raw)
	if strings.HasPrefix(text, "\ufeff") {
		text = strings.TrimPrefix(text, "\ufeff")
	}
	return ParsePack(text, path)
}

func loadPackHTTPS(pathOrURL string) (*PluginPack, error) {
	fetchURL := pathOrURL
	if packFetchURLRewrite != nil {
		fetchURL = packFetchURLRewrite(pathOrURL)
	}
	body, err := fetchPackBody(fetchURL)
	if err != nil {
		return nil, packErrorf("Could not fetch pack from %s: %v", pathOrURL, err)
	}
	if int64(len(body)) > MaxPackBytes {
		return nil, packErrorf("Pack payload exceeds the 1 MiB size limit.")
	}
	text := string(body)
	if strings.HasPrefix(text, "\ufeff") {
		text = strings.TrimPrefix(text, "\ufeff")
	}
	return ParsePack(text, pathOrURL)
}

func fetchPackBody(rawURL string) ([]byte, error) {
	cl, err := httpx.New(httpx.Options{
		Timeout:      packFetchTimeout,
		MaxBodyBytes: MaxPackBytes,
		CapLabel:     "pack ",
		Transport:    packFetchHTTPTransport,
		NoProxyEnv:   packFetchURLRewrite != nil, // loopback mocks must not use HTTPS_PROXY
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}
