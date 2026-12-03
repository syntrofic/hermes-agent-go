package tools

import (
	"regexp"
	"strings"
)

const (
	browserDefaultTimeout = 300
	browserMinTimeout     = 5
	browserMaxTimeout     = 1800
	browserEmptyCode      = "No code provided. Pass Python that uses the pre-imported helpers, e.g. " +
		"new_tab(\"https://example.com\") then print(page_info())."
	browserMissingHarness = "browser-harness is missing from Hermes's Python environment. " +
		"Run `hermes update` to re-sync it."
	browserSecretURL   = "Blocked: URL contains what appears to be an API key or token. Secrets must not be sent in URLs."
	browserMetadataURL = "Blocked: URL targets a cloud metadata endpoint"
	browserPrivateURL  = "Blocked: URL targets a private or internal address"
)

var browserSessionRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
var browserURLRe = regexp.MustCompile(`(?i)https?://[^\s'"\\)]+`)

// Test hook: after official policy, production stays nil (missing-harness typography).
var browserExecHook func(code, session string, timeoutS int) string

func clampBrowserTimeout(args map[string]any) int {
	if _, ok := args["timeout_s"]; !ok || args["timeout_s"] == nil {
		return browserDefaultTimeout
	}
	n := argInt(args, "timeout_s", browserDefaultTimeout)
	if n < browserMinTimeout {
		return browserMinTimeout
	}
	if n > browserMaxTimeout {
		return browserMaxTimeout
	}
	return n
}

// codeURLVerdict walks http(s) literals in code. Secret/metadata/private
// typography matches official evaluate_url_safety. DNS for hostnames uses the
// existing fail-closed isSafeURL.
func codeURLVerdict(code string) string {
	for _, raw := range browserURLRe.FindAllString(code, -1) {
		u := strings.TrimRight(raw, ".,;")
		if urlCarriesSecret(u) {
			return browserSecretURL
		}
		if isAlwaysBlockedURL(u) {
			return browserMetadataURL
		}
		if !isSafeURL(normalizeURLForRequest(u)) {
			return browserPrivateURL
		}
	}
	return ""
}

// BrowserExec validates official arguments and pre-scans URL literals.
// It never launches a browser; a hook may supply a success path after policy.
func BrowserExec(args map[string]any, env Env) string {
	_ = env
	code, _ := args["code"].(string)
	if strings.TrimSpace(code) == "" {
		return officialJSON(map[string]any{"error": browserEmptyCode})
	}
	session := strings.TrimSpace(argString(args, "session", ""))
	if session != "" && !browserSessionRE.MatchString(session) {
		return officialJSON(map[string]any{
			"error": "Invalid session name " + pyRepr(session) + ": use 1-64 letters, digits, dashes, or underscores (e.g. 'r7k2').",
		})
	}
	if err := codeURLVerdict(code); err != "" {
		return officialJSON(map[string]any{"error": err})
	}
	timeout := clampBrowserTimeout(args)
	if browserExecHook != nil {
		return browserExecHook(code, session, timeout)
	}
	return officialJSON(map[string]any{"error": browserMissingHarness})
}
