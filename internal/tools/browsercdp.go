package tools

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/browser"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const browserCDPDocsURL = "https://chromedevtools.github.io/devtools-protocol/"

var browserCDPAlwaysBinary = map[string][][]string{
	"Page.captureScreenshot":             {{"data"}},
	"Page.printToPDF":                    {{"data"}},
	"Network.streamResourceContent":      {{"bufferedData"}},
	"HeadlessExperimental.beginFrame":    {{"screenshotData"}},
	"CacheStorage.requestCachedResponse": {{"response", "body"}},
}

var browserCDPFlaggedBinary = map[string][][]string{
	"Network.getResponseBody":    {{"body"}},
	"Fetch.getResponseBody":      {{"body"}},
	"IO.read":                    {{"data"}},
	"Network.getRequestPostData": {{"postData"}},
}

var browserCDPPrivatePageAllowed = map[string]bool{
	"Browser.getVersion": true, "Target.getTargets": true, "Target.attachToTarget": true,
	"Target.detachFromTarget": true, "Target.createTarget": true, "Target.activateTarget": true,
	"Target.closeTarget": true, "Page.navigate": true, "Page.reload": true, "Page.stopLoading": true,
}

var browserCDPNonFetching = map[string]bool{
	"Network.setBlockedURLs": true, "Network.setRequestInterception": true, "Fetch.enable": true,
	"Page.handleJavaScriptDialog": true, "Network.setCookie": true, "Network.setCookies": true,
	"Network.deleteCookies": true, "Storage.setCookies": true,
}

// BrowserCDP sends the upstream raw-CDP command with the same private-page and
// URL-literal guard. Model-facing results cross forced vault redaction.
func BrowserCDP(args map[string]any, env Env) string {
	method := strings.TrimSpace(argString(args, "method", ""))
	if method == "" {
		return browserCDPError("'method' is required (e.g. 'Target.getTargets')", method)
	}
	if raw := args["params"]; raw != nil {
		if _, ok := raw.(map[string]any); !ok {
			return browserCDPError(fmt.Sprintf("'params' must be an object/dict, got %T", raw), method)
		}
	}
	params, _ := args["params"].(map[string]any)
	if params == nil {
		params = map[string]any{}
	}
	targetID := strings.TrimSpace(argString(args, "target_id", ""))
	frameID := strings.TrimSpace(argString(args, "frame_id", ""))
	timeout := float64(argInt(args, "timeout", 30))
	if timeout <= 0 {
		timeout = 30
	}
	timeout = math.Min(math.Max(timeout, 1), 300)
	endpoint := browser.DefaultManager.Raw(env.HermesHome)
	if endpoint == "" {
		return browserCDPError("No CDP endpoint is available. Run '/browser connect' to attach to a running Chrome, Brave, Chromium, or Edge browser, or set 'browser.cdp_url' in config.yaml.", method)
	}
	resolved, err := browser.Resolve(context.Background(), endpoint)
	if err != nil {
		return browserCDPError(browser.RedactURL(err.Error()), method)
	}
	guardTarget := targetID
	if frameID != "" {
		guardTarget = frameID
	}
	if problem := browserCDPPrivateGuard(method, params, guardTarget, resolved, env); problem != "" {
		return browserCDPError(problem, method)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout*float64(time.Second))+2*time.Second)
	defer cancel()
	var result map[string]any
	var sessionID string
	if frameID != "" {
		task := env.TaskID
		if task == "" {
			task = "default"
		}
		supervisor, err := browser.DefaultManager.EnsureSupervisor(ctx, browser.ProfileKey(env.HermesHome), task, resolved)
		if err != nil {
			return browserCDPError("No CDP supervisor is attached for this task. Call browser_exec or /browser connect first so the supervisor can attach; Page.getFrameTree lists the frame ids you can pass here.", method)
		}
		var ok bool
		sessionID, ok = supervisor.FrameSession(frameID)
		if sessionID == "" || !ok {
			return browserCDPError(fmt.Sprintf("frame_id %q is not an out-of-process iframe with an active CDP session. For same-origin iframes, use the parent page's contentWindow/contentDocument.", frameID), method)
		}
		result, err = supervisor.EvaluateOn(ctx, sessionID, method, params, time.Duration(timeout*float64(time.Second)))
		if err != nil {
			return browserCDPError("CDP call via supervisor failed: "+browser.RedactURL(err.Error()), method)
		}
	} else {
		result, err = browser.CallOnce(ctx, resolved, method, params, targetID, browser.Options{CallTimeout: time.Duration(timeout * float64(time.Second))})
		if err != nil {
			return browserCDPError(browser.RedactURL(err.Error()), method)
		}
	}
	result = redactCDPResult(method, result, browserCDPAlwaysBinary[method], browserCDPFlaggedBinary[method], browser.ProfileKey(env.HermesHome), 0).(map[string]any)
	payload := map[string]any{"success": true, "method": method, "result": result}
	if targetID != "" {
		payload["target_id"] = targetID
	}
	if frameID != "" {
		payload["frame_id"], payload["session_id"] = frameID, sessionID
	}
	return officialJSON(payload)
}

func browserCDPError(message, method string) string {
	payload := map[string]any{"error": redact.Force(browser.RedactURL(message))}
	if method != "" {
		payload["method"] = method
		payload["cdp_docs"] = browserCDPDocsURL
	}
	return officialJSON(payload)
}

func browserCDPPrivateGuard(method string, params map[string]any, targetID, endpoint string, env Env) string {
	guardActive := !argBool(map[string]any{"value": browser.Policy(env.HermesHome, "allow_private_urls")}, "value", false)
	checkLiteral := func(raw string) string {
		if isAlwaysBlockedURL(raw) {
			return browserMetadataURL
		}
		if guardActive && !isSafeURL(normalizeURLForRequest(raw)) {
			return browserPrivateURL
		}
		return ""
	}
	switch method {
	case "Page.navigate":
		if raw := strings.TrimSpace(argString(params, "url", "")); raw != "" {
			if isAlwaysBlockedURL(raw) {
				return "Blocked: CDP " + method + " targets a cloud metadata endpoint (" + raw + ")."
			}
			if guardActive && !isSafeURL(normalizeURLForRequest(raw)) {
				return "Blocked: CDP Page.navigate target is a private or internal address (" + raw + ")."
			}
		}
	case "Target.createTarget":
		raw := strings.TrimSpace(argString(params, "url", ""))
		if raw != "" && !strings.EqualFold(raw, "about:blank") {
			if isAlwaysBlockedURL(raw) {
				return "Blocked: CDP " + method + " targets a cloud metadata endpoint (" + raw + ")."
			}
			if guardActive && !isSafeURL(normalizeURLForRequest(raw)) {
				return "Blocked: CDP Target.createTarget url is a private or internal address (" + raw + ")."
			}
		}
	case "Runtime.evaluate":
		expression := argString(params, "expression", "")
		for _, raw := range browserCDPURLLiterals(expression, false) {
			raw = strings.TrimRight(raw, ".,;")
			if isAlwaysBlockedURL(raw) {
				return "Blocked: CDP Runtime.evaluate expression targets a cloud metadata endpoint (" + raw + ")."
			}
			if guardActive && checkLiteral(raw) != "" {
				return "Blocked: CDP Runtime.evaluate expression targets a private or internal address (" + strings.TrimRight(raw, ".,;") + ")."
			}
		}
	}
	literals := []string{}
	if !strings.HasPrefix(method, "Input.") && !browserCDPNonFetching[method] {
		literals = browserParamURLLiterals(params, "")
	}
	for _, raw := range literals {
		if isAlwaysBlockedURL(raw) || strings.HasPrefix(raw, "//") && browserRelativeMetadata(raw) {
			return "Blocked: CDP " + method + " targets a cloud metadata endpoint (" + raw + ")."
		}
		if guardActive && (strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")) && checkLiteral(raw) != "" {
			return "Blocked: CDP " + method + " params target a private or internal address (" + raw + ")."
		}
	}
	if !guardActive || browserCDPPrivatePageAllowed[method] {
		return ""
	}
	conn, err := browser.Dial(context.Background(), endpoint, browser.Options{Timeout: 3 * time.Second, CallTimeout: 3 * time.Second})
	if err != nil {
		return fmt.Sprintf("Blocked: could not read the browser's targets to verify that raw CDP method %q cannot reach a private or internal page.", method)
	}
	defer conn.Close()
	targets, err := conn.Targets(context.Background())
	if err != nil {
		return fmt.Sprintf("Blocked: could not read the browser's targets to verify that raw CDP method %q cannot reach a private or internal page.", method)
	}
	privateURL := browserCurrentPagePrivateURL(targets, targetID)
	if privateURL != "" {
		return fmt.Sprintf("Blocked: page URL targets a private or internal address (%s). Raw CDP method %q could expose private page content or state.", privateURL, method)
	}
	return ""
}

func browserCurrentPagePrivateURL(targets []map[string]any, targetID string) string {
	originless := func(raw string) bool {
		lower := strings.ToLower(raw)
		for _, prefix := range []string{"about:", "chrome:", "chrome-untrusted:", "chrome-search:", "devtools:", "edge:", "brave:"} {
			if strings.HasPrefix(lower, prefix) {
				return true
			}
		}
		return false
	}
	var acted map[string]any
	if targetID != "" {
		for _, target := range targets {
			if strMapValue(target["targetId"]) == targetID {
				acted = target
				break
			}
		}
	}
	if rawURL := strMapValue(acted["url"]); rawURL != "" && browserURLBlocked(rawURL) {
		return rawURL
	}
	if acted != nil && acted["type"] == "page" && strMapValue(acted["url"]) != "" {
		return ""
	}
	for _, target := range targets {
		if target["type"] != "page" {
			continue
		}
		rawURL := strMapValue(target["url"])
		if rawURL != "" && !originless(rawURL) && browserURLBlocked(rawURL) {
			return rawURL
		}
	}
	return ""
}

func browserURLBlocked(raw string) bool {
	return isAlwaysBlockedURL(raw) || !isSafeURL(raw)
}

func browserParamURLLiterals(value any, key string) []string {
	var out []string
	switch v := value.(type) {
	case string:
		if key == "url" && strings.TrimSpace(v) != "" {
			out = append(out, strings.TrimSpace(v))
		}
		out = append(out, browserCDPURLLiterals(v, true)...)
	case map[string]any:
		for k, item := range v {
			out = append(out, browserParamURLLiterals(item, k)...)
		}
	case []any:
		for _, item := range v {
			out = append(out, browserParamURLLiterals(item, key)...)
		}
	}
	return out
}

func browserRelativeMetadata(raw string) bool {
	u, err := url.Parse("http:" + raw)
	return err == nil && isAlwaysBlockedURL(u.String())
}

var browserCDPSchemeRelativeRE = regexp.MustCompile(`(?i)(^|[^a-z0-9_:/\\])([/\\]{2,}[^\s'"` + "`" + `)\],<>]*)`)

func browserCDPURLLiterals(text string, protocolRelative bool) []string {
	out := []string{}
	for _, raw := range browserURLRe.FindAllString(text, -1) {
		out = append(out, strings.TrimRight(raw, ".,;"))
	}
	if protocolRelative {
		for _, match := range browserCDPSchemeRelativeRE.FindAllStringSubmatch(text, -1) {
			if len(match) > 2 {
				out = append(out, strings.TrimRight(match[2], ".,;"))
			}
		}
	}
	return out
}

func redactCDPResult(method string, value any, always, flagged [][]string, profile string, depth int) any {
	if depth >= 320 {
		return "[redacted: nesting limit]"
	}
	switch v := value.(type) {
	case string:
		return redact.Force(browser.RedactURL(redact.RedactProfileVaultValues(profile, v)))
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = redactCDPResult(method, v[i], nil, nil, profile, depth+1)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		binary := v["base64Encoded"] == true
		for key, item := range v {
			opaque := pathAt(always, key) || binary && pathAt(flagged, key)
			if text, ok := item.(string); ok && opaque {
				out[redact.Force(key)] = text
				continue
			}
			out[redact.Force(key)] = redactCDPResult(method, item, descendPaths(always, key), descendPaths(flagged, key), profile, depth+1)
		}
		return out
	default:
		return value
	}
}

func pathAt(paths [][]string, key string) bool {
	for _, path := range paths {
		if len(path) == 1 && path[0] == key {
			return true
		}
	}
	return false
}

func descendPaths(paths [][]string, key string) [][]string {
	var out [][]string
	for _, path := range paths {
		if len(path) > 1 && path[0] == key {
			out = append(out, path[1:])
		}
	}
	return out
}

func strMapValue(value any) string {
	text, _ := value.(string)
	return text
}

// BrowserDialog responds to a dialog held by the profile-scoped supervisor.
func BrowserDialog(args map[string]any, env Env) string {
	action := strings.TrimSpace(argString(args, "action", ""))
	if action != "accept" && action != "dismiss" {
		return officialJSON(map[string]any{"success": false, "error": "action must be 'accept' or 'dismiss'"})
	}
	task := env.TaskID
	if task == "" {
		task = "default"
	}
	supervisor := browser.DefaultManager.Supervisor(env.HermesHome, task)
	if supervisor == nil {
		return officialJSON(map[string]any{"success": false, "error": "No CDP supervisor is attached to this task: no browser session has been started yet. Call browser_exec or /browser connect first."})
	}
	dialog, err := supervisor.RespondDialog(context.Background(), action, argString(args, "prompt_text", ""), strings.TrimSpace(argString(args, "dialog_id", "")))
	if err != nil {
		return officialJSON(map[string]any{"success": false, "error": redact.Force(err.Error())})
	}
	return officialJSON(map[string]any{"success": true, "action": action, "dialog": dialog})
}
