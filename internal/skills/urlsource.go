package skills

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// UrlSource is official tools.skills_hub_sources.UrlSource (SKILL.md URL fetch).
type UrlSource struct{}

func (UrlSource) SourceID() string               { return "url" }
func (UrlSource) CurrentRevision(string) string  { return "" }
func (UrlSource) Search(string, int) []SkillMeta { return nil }

func (UrlSource) matches(identifier string) bool {
	raw := strings.TrimSpace(identifier)
	parsed, err := url.Parse(raw)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") &&
		!strings.Contains(raw, "/.well-known/skills/") && strings.HasSuffix(strings.ToLower(parsed.Path), ".md")
}

var urlSkillName = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

func ValidURLSkillName(name string) bool {
	candidate := strings.ToLower(strings.TrimSpace(name))
	switch candidate {
	case "", "skill", "readme", "index", "unnamed-skill":
		return false
	}
	return urlSkillName.MatchString(candidate)
}

func resolvedURLName(fm map[string]any, raw string) string {
	if name, ok := fm["name"].(string); ok && ValidURLSkillName(name) {
		return strings.TrimSpace(name)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.FieldsFunc(u.EscapedPath(), func(r rune) bool { return r == '/' })
	if len(parts) == 0 {
		return ""
	}
	last := parts[len(parts)-1]
	if len(parts) >= 2 && strings.EqualFold(last, "skill.md") && ValidURLSkillName(parts[len(parts)-2]) {
		return parts[len(parts)-2]
	}
	if strings.HasSuffix(strings.ToLower(last), ".md") {
		last = last[:len(last)-3]
	}
	if ValidURLSkillName(last) {
		return last
	}
	return ""
}

func (u UrlSource) load(identifier string) (*SkillMeta, string) {
	if !u.matches(identifier) {
		return nil, ""
	}
	raw := strings.TrimSpace(identifier)
	content, err := httpGetSkill(raw)
	if err != nil {
		return nil, ""
	}
	fm, _ := ParseFrontmatter(strings.TrimPrefix(content, "\ufeff"))
	name := resolvedURLName(fm, raw)
	description, _ := fm["description"].(string)
	return &SkillMeta{Name: name, Description: description, Path: name, Identifier: raw, Source: "url",
		TrustLevel: "community", Extra: map[string]any{"url": raw, "awaiting_name": name == ""}}, content
}

func (u UrlSource) Inspect(identifier string) *SkillMeta {
	meta, _ := u.load(identifier)
	return meta
}

func frontmatterDesc(skillMD string) string {
	fm, _ := ParseFrontmatter(skillMD)
	d, _ := fm["description"].(string)
	return d
}

func (u UrlSource) Fetch(identifier string) *SkillBundle {
	meta, text := u.load(identifier)
	if meta == nil {
		return nil
	}
	paths, ok := skillSupportPaths(text)
	if !ok {
		return nil
	}
	files := map[string]string{"SKILL.md": text}
	origin, err := url.Parse(meta.Identifier)
	if err != nil {
		return nil
	}
	for _, p := range paths {
		support := origin.ResolveReference(&url.URL{Path: p})
		if support.Host != origin.Host {
			return nil
		}
		content, err := httpGetSkill(support.String())
		if err == nil {
			files[p] = content
		}
	}
	return &SkillBundle{Name: meta.Name, Source: "url", Identifier: meta.Identifier, TrustLevel: "community", Files: files,
		Metadata: map[string]any{"url": meta.Identifier, "source_url": meta.Identifier, "awaiting_name": meta.Name == ""}}
}

func allowPrivateURLs() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_ALLOW_PRIVATE_URLS")))
	return v == "1" || v == "true" || v == "yes"
}

func skillHTTPAllowed(ip net.IP) bool {
	if ip == nil || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() {
		return false
	}
	if ip.Equal(net.ParseIP("100.100.100.200")) || ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return false
	}
	if allowPrivateURLs() {
		return true
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&192 == 64 {
		return false
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate()
}

func checkSkillFetchURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("unsafe URL")
	}
	host := u.Hostname()
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") && !allowPrivateURLs() {
		return fmt.Errorf("unsafe URL")
	}
	if ip := net.ParseIP(host); ip != nil && !skillHTTPAllowed(ip) {
		return fmt.Errorf("unsafe URL")
	}
	return nil
}

func httpGetSkill(raw string) (string, error) {
	if err := checkSkillFetchURL(raw); err != nil {
		return "", err
	}
	// Validate the actual resolved peer on every new connection, including
	// support files and redirects. A preliminary hostname check is insufficient.
	dialer := net.Dialer{Timeout: 20 * time.Second, Control: func(network, addr string, c syscall.RawConn) error {
		host, _, err := net.SplitHostPort(addr)
		if err != nil || !skillHTTPAllowed(net.ParseIP(host)) {
			return fmt.Errorf("unsafe URL")
		}
		return nil
	}}
	tr := &http.Transport{DialContext: dialer.DialContext, DisableKeepAlives: true}
	cl := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return fmt.Errorf("too many redirects")
		}
		return checkSkillFetchURL(next.URL.String())
	}}
	resp, err := cl.Get(raw)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil {
		return "", err
	}
	if len(data) > 2<<20 {
		return "", fmt.Errorf("skill file exceeds download limit")
	}
	return string(data), nil
}
