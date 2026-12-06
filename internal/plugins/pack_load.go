package plugins

import (
	"os"
	"path/filepath"
	"strings"
)

// LoadPack is official load_pack for a local file path. HTTPS fetch is deferred
// (catalog/httpx batch); https:// URLs return a clear PackError for now only if
// we choose not to fetch — callers that need live HTTPS wait for that PR.
// Non-https URL schemes are refused; missing / oversized files error like official.
func LoadPack(pathOrURL string) (*PluginPack, error) {
	if strings.HasPrefix(pathOrURL, "https://") {
		return nil, packErrorf("Could not fetch pack from %s: HTTPS pack fetch not available in this build yet", pathOrURL)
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
	// utf-8-sig: drop BOM if present
	text := string(raw)
	if strings.HasPrefix(text, "\ufeff") {
		text = strings.TrimPrefix(text, "\ufeff")
	}
	return ParsePack(text, path)
}
