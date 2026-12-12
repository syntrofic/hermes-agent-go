package tools

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func websiteRule(raw string) string {
	rule := strings.ToLower(strings.TrimSpace(raw))
	if rule == "" || strings.HasPrefix(rule, "#") {
		return ""
	}
	if strings.Contains(rule, "://") {
		u, err := url.Parse(rule)
		if err != nil {
			return ""
		}
		rule = u.Hostname()
	}
	rule, _, _ = strings.Cut(rule, "/")
	return strings.TrimPrefix(strings.TrimRight(strings.TrimSpace(rule), "."), "www.")
}

// Website rules are profile local. Consult the same policy at each redirect
// as for the initial request, separately from the mandatory address checks.
func websiteBlockReason(raw string, env Env) string {
	reason, _ := websitePolicyBlock(raw, env)
	return reason
}

func websitePolicyBlock(raw string, env Env) (string, map[string]any) {
	dir := env.HermesHome
	if dir == "" {
		dir = home.Dir()
	}
	cfg, err := config.LoadUser(filepath.Join(dir, "config.yaml"))
	if err != nil || cfg == nil {
		return "", nil
	}
	attr := func(key string) any {
		v, _ := config.GetNested(cfg, []string{"security", "website_blocklist", key})
		return v
	}
	if attr("enabled") != true {
		return "", nil
	}
	host := strings.TrimPrefix(strings.TrimRight(urlHostname(raw), "."), "www.")
	if host == "" {
		return "", nil
	}
	check := func(rule, source string) (string, map[string]any) {
		rule = websiteRule(rule)
		if rule == "" {
			return "", nil
		}
		match := host == rule || strings.HasSuffix(host, "."+rule)
		if strings.HasPrefix(rule, "*.") {
			match, _ = filepath.Match(rule, host)
		}
		if match {
			return fmt.Sprintf("Blocked by website policy: '%s' matched rule '%s' from %s", host, rule, source), map[string]any{"host": host, "rule": rule, "source": source}
		}
		return "", nil
	}
	for _, domain := range stringList(attr("domains")) {
		if reason, metadata := check(domain, "config"); reason != "" {
			return reason, metadata
		}
	}
	for _, file := range stringList(attr("shared_files")) {
		path := expandPath(file, dir, env.Home)
		st, err := os.Stat(path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
			if reason, metadata := check(line, path); reason != "" {
				return reason, metadata
			}
		}
	}
	return "", nil
}
