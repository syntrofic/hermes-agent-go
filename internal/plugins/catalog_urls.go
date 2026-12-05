package plugins

import (
	"net/url"
	"strings"
)

// Official plugin_catalog IMAGE_HOSTS / IMAGE_HOST_SUFFIX (declaration only; no fetch).
var (
	imageHosts       = map[string]bool{"raw.githubusercontent.com": true, "github.com": true}
	imageHostSuffix  = ".githubusercontent.com"
)

// isAllowedImageURL is official is_allowed_image_url: https on a GitHub image host.
func isAllowedImageURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return false
	}
	return imageHosts[host] || strings.HasSuffix(host, imageHostSuffix)
}

// isHTTPSURL is official is_https_url for docs_url: https with a host (no javascript:/data:).
func isHTTPSURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	return strings.TrimSpace(u.Hostname()) != ""
}

func catalogImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !isAllowedImageURL(s) {
		return ""
	}
	return s
}

func catalogDocsURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !isHTTPSURL(s) {
		return ""
	}
	return s
}

func catalogScreenshotURLs(raw any) []string {
	var out []string
	for _, s := range strListAny(raw) {
		if isAllowedImageURL(s) {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
