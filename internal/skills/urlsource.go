package skills

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

// UrlSource is official tools.skills_hub_sources.UrlSource (SKILL.md URL fetch).
type UrlSource struct{}

func (UrlSource) SourceID() string               { return "url" }
func (UrlSource) CurrentRevision(string) string  { return "" }
func (UrlSource) Search(string, int) []SkillMeta { return nil }

func (u UrlSource) matches(identifier string) bool {
	ident := strings.TrimSpace(identifier)
	if !strings.HasPrefix(ident, "http://") && !strings.HasPrefix(ident, "https://") {
		return false
	}
	return strings.HasSuffix(strings.ToLower(ident), ".md")
}

func (u UrlSource) Inspect(identifier string) *SkillMeta {
	b := u.Fetch(identifier)
	if b == nil {
		return nil
	}
	return &SkillMeta{
		Name: b.Name, Description: frontmatterDesc(b.Files["SKILL.md"]),
		Source: "url", Identifier: b.Identifier, TrustLevel: "community",
	}
}

func frontmatterDesc(skillMD string) string {
	fm, _ := ParseFrontmatter(skillMD)
	d, _ := fm["description"].(string)
	return d
}

func (u UrlSource) Fetch(identifier string) *SkillBundle {
	if !u.matches(identifier) {
		return nil
	}
	rawURL := strings.TrimSpace(identifier)
	if err := checkSkillFetchURL(rawURL); err != nil {
		return nil
	}
	text, err := httpGetSkill(rawURL)
	if err != nil || text == "" {
		return nil
	}
	if strings.HasPrefix(text, "\ufeff") {
		text = text[len("\ufeff"):]
	}
	fm, _ := ParseFrontmatter(text)
	name, _ := fm["name"].(string)
	if name == "" {
		base := path.Base(rawURL)
		name = strings.TrimSuffix(base, path.Ext(base))
		name = strings.ToLower(name)
	}
	files := map[string]string{"SKILL.md": text}
	nameFromFM, _ := fm["name"].(string)
	return &SkillBundle{
		Name: name, Source: "url", Identifier: rawURL, TrustLevel: "community",
		Files: files, Metadata: map[string]any{
			"url": rawURL, "source_url": rawURL, "awaiting_name": strings.TrimSpace(nameFromFM) == "",
		},
	}
}

func allowPrivateURLs() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_ALLOW_PRIVATE_URLS")))
	return v == "1" || v == "true" || v == "yes"
}

func checkSkillFetchURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("unsafe URL")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("unsafe URL")
	}
	if allowPrivateURLs() {
		return nil
	}
	if host == "localhost" || host == "127.0.0.1" || host == "::1" {
		return fmt.Errorf("unsafe URL")
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return fmt.Errorf("unsafe URL")
		}
	}
	return nil
}

func httpGetSkill(raw string) (string, error) {
	cl := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// GitHubSource is a minimal adapter so owner/repo/... identifiers attempt a fetch
// and surface official "Could not download" when offline / unresolved.
type GitHubSource struct{}

func (GitHubSource) SourceID() string               { return "github" }
func (GitHubSource) CurrentRevision(string) string  { return "" }
func (GitHubSource) Search(string, int) []SkillMeta { return nil }
func (GitHubSource) Inspect(string) *SkillMeta      { return nil }

func (g GitHubSource) Fetch(identifier string) *SkillBundle {
	// Network Contents API deferred; return nil so install prints download failure
	// for slash-containing hub identifiers that are not official/url.
	_ = identifier
	return nil
}

func (g GitHubSource) Claims(identifier string) bool {
	id := strings.TrimSpace(identifier)
	if id == "" || strings.HasPrefix(id, "http://") || strings.HasPrefix(id, "https://") {
		return false
	}
	if strings.HasPrefix(id, "official/") || strings.HasPrefix(id, "well-known:") {
		return false
	}
	parts := strings.Split(id, "/")
	return len(parts) >= 3 // owner/repo/path...
}
