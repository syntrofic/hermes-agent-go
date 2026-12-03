package tools

import (
	"encoding/base64"
	"os"
	"strings"
)

const (
	visionImageURLRequired  = "image_url is required"
	visionBlockedURL        = "blocked: unsafe or private URL"
	visionSecretURL         = "Blocked: URL contains what appears to be an API key or token. Secrets must not be sent in URLs."
	visionUnsupportedScheme = "Unrecognized image source scheme. Use an http(s) URL, a local " +
		"file path, a file:// URI, or a data: URL."
	visionDataNotBase64 = "data: URL must be base64-encoded"
	visionInvalidRegion = "Invalid region: expected [x1, y1, x2, y2] as four numbers " +
		"(pixel coordinates in the original image)."
)

// Test hook: after official source/policy checks, production stays nil
// (no live vision API).
var visionAnalyzeHook func(imageURL, question string, region []int) string

func visionErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func parseVisionRegion(v any) ([]int, string) {
	if v == nil {
		return nil, ""
	}
	var nums []float64
	switch t := v.(type) {
	case []any:
		for _, item := range t {
			switch n := item.(type) {
			case float64:
				nums = append(nums, n)
			case int:
				nums = append(nums, float64(n))
			default:
				return nil, visionInvalidRegion
			}
		}
	default:
		return nil, visionInvalidRegion
	}
	if len(nums) != 4 {
		return nil, visionInvalidRegion
	}
	out := make([]int, 4)
	for i, n := range nums {
		out[i] = int(n)
	}
	return out, ""
}

func checkVisionHTTP(url string) string {
	if urlCarriesSecret(url) {
		return visionSecretURL
	}
	if !isSafeURL(normalizeURLForRequest(url)) {
		return visionBlockedURL
	}
	return ""
}

func checkVisionLocalPath(raw string, env Env) string {
	candidate := raw
	if strings.HasPrefix(strings.ToLower(candidate), "file://") {
		candidate = candidate[len("file://"):]
	}
	// Official typography uses Path(expanduser(candidate)), which stays
	// relative when the input is relative.
	display := candidate
	if strings.HasPrefix(display, "~") {
		display = expandPath(display, env.Cwd, env.Home)
	}
	resolved := expandPath(candidate, env.Cwd, env.Home)
	st, err := os.Stat(resolved)
	if err != nil || st.IsDir() {
		return "media file not found: '" + display + "'"
	}
	if err := getReadBlockError(raw, resolved, env); err != "" {
		return err
	}
	// Official write/read credential floor (home keys, hermes stores). Stricter
	// than a bare existence check; typography follows official Read denied copy.
	if classifyWriteDenial(resolved, env) == "credential" {
		return "Read denied: '" + resolved + "' is a protected system/credential file."
	}
	return ""
}

func checkVisionDataURL(s string) string {
	header, payload, _ := strings.Cut(s, ",")
	if !strings.Contains(header, ";base64") {
		return visionDataNotBase64
	}
	if _, err := base64.StdEncoding.DecodeString(payload); err != nil {
		// official: invalid base64 in data: URL: {exc}
		return "invalid base64 in data: URL: " + err.Error()
	}
	return ""
}

// VisionAnalyze validates official sources and region typography, then uses a
// mock hook or returns an explicit no-backend error. It never calls a live
// vision API and never downloads an untrusted URL.
func VisionAnalyze(args map[string]any, env Env) string {
	raw, _ := args["image_url"].(string)
	imageURL := strings.TrimSpace(raw)
	if imageURL == "" {
		return visionErr(visionImageURLRequired)
	}
	question, _ := args["question"].(string)
	region, regionErr := parseVisionRegion(args["region"])
	if regionErr != "" {
		return visionErr(regionErr)
	}

	low := strings.ToLower(imageURL)
	switch {
	case strings.HasPrefix(low, "data:"):
		if err := checkVisionDataURL(imageURL); err != "" {
			return visionErr(err)
		}
	case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
		if err := checkVisionHTTP(imageURL); err != "" {
			return visionErr(err)
		}
		// Policy passed, but this slice never dials. Hook may still answer.
	case strings.Contains(low, "://") && !strings.HasPrefix(low, "file://"):
		return visionErr(visionUnsupportedScheme)
	default:
		if err := checkVisionLocalPath(imageURL, env); err != "" {
			return visionErr(err)
		}
	}

	if visionAnalyzeHook != nil {
		return visionAnalyzeHook(imageURL, question, region)
	}
	return visionErr("No vision provider configured. vision_analyze cannot call a live vision API in hermes-agent-go yet.")
}
