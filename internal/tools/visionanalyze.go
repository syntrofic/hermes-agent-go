package tools

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/imageutil"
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

// Optional test hook runs after the shared source and policy checks.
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
	real := resolveExistingOrJoin(resolved)
	if err := getReadBlockError(raw, real, env); err != "" {
		return err
	}
	// Official write/read credential floor (home keys, hermes stores). Stricter
	// than a bare existence check; typography follows official Read denied copy.
	if classifyWriteDenial(resolved, env) == "credential" || classifyWriteDenial(real, env) == "credential" {
		return "Read denied: '" + resolved + "' is a protected system/credential file."
	}
	return ""
}

// VisionAnalyzer is bound to the authenticated agent turn. It receives
// inline media, without the source pathname or remote URL.
type VisionAnalyzer func(prompt, mime, encoded string) (string, error)

func visionAnalysisError(err error) string {
	detail := RedactSensitiveTextForce(err.Error())
	explanation := "There was a problem with the request and the image could not be analyzed."
	lower := strings.ToLower(detail)
	contains := func(values ...string) bool {
		for _, v := range values {
			if strings.Contains(lower, v) {
				return true
			}
		}
		return false
	}
	switch {
	case contains("402", "insufficient", "payment required", "credits", "billing"):
		explanation = "Insufficient credits or payment required. Please top up your API provider account and try again."
	case contains("does not support", "not support image", "content_policy", "multimodal", "unrecognized request argument", "image input"):
		explanation = "The model does not support vision or our request was not accepted by the server."
	case contains("invalid_request", "image_url"):
		explanation = "The vision API rejected the image. This can happen when the image is in an unsupported format, corrupted, or still too large after auto-resize. Try a smaller JPEG/PNG and retry."
	}
	return officialJSON(map[string]any{"success": false, "error": "Error analyzing image: " + detail, "analysis": explanation + " Error: " + detail})
}

func VisionAnalyze(args map[string]any, env Env) string {
	raw, _ := args["image_url"].(string)
	source := strings.TrimSpace(raw)
	if source == "" {
		return visionErr(visionImageURLRequired)
	}
	question, _ := args["question"].(string)
	region, msg := parseVisionRegion(args["region"])
	if msg != "" {
		return visionErr(msg)
	}
	var data []byte
	var path, url string
	low := strings.ToLower(source)
	switch {
	case strings.HasPrefix(low, "data:"):
		data, msg = decodeImageSource(source)
	case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
		url = normalizeURLForRequest(source)
		msg = checkedImageURL(url, env)
	case strings.Contains(low, "://") && !strings.HasPrefix(low, "file://"):
		msg = visionUnsupportedScheme
	default:
		path, msg = visionLocalPath(source, env)
	}
	if msg != "" {
		return visionErr(msg)
	}
	if visionAnalyzeHook != nil {
		return visionAnalyzeHook(source, question, region)
	}
	var err error
	switch {
	case path != "":
		data, err = readImageFile(path, env)
	case url != "":
		data, err = fetchVisionImage(url, env, publicMediaTransport())
	}
	if err != nil {
		return visionAnalysisError(err)
	}
	if env.Vision == nil {
		return visionErr("No vision provider configured.")
	}
	prepared, err := prepareVisionImage(data, region)
	if err != nil {
		return visionAnalysisError(err)
	}
	if env.VisionNative != nil {
		profileHome, cfg := loadVisionHistoryConfig(env)
		bounded, err := imageutil.PrepareImage(prepared.data, resolveVisionEmbedTargetBytes(cfg))
		if err != nil {
			return visionAnalysisError(err)
		}
		data, err := os.ReadFile(bounded.Path)
		_ = os.Remove(bounded.Path)
		_ = os.Remove(filepath.Dir(bounded.Path))
		if err != nil {
			return visionAnalysisError(err)
		}
		prepared = visionImage{data: data, mime: bounded.MIME, width: bounded.Width, height: bounded.Height, note: bounded.Note}
		key := visionSourceKey(prepared.mime, prepared.data)
		release, refusal := reserveVisionEmbed(profileHome, env.TaskID, key, cfg, env.DelegateDepth > 0, env.VisionRepeatCap)
		if refusal != "" {
			return visionErr(refusal)
		}
		result, err := env.VisionNative(promptForVision(question), prepared.mime, base64.StdEncoding.EncodeToString(prepared.data))
		if err != nil {
			release()
			return visionAnalysisError(err)
		}
		release()
		return result
	}
	if prepared.encodedSize() > visionPayloadLimit {
		prepared, err = resizeVisionImage(prepared, visionResizeTarget)
		if err != nil {
			return visionAnalysisError(err)
		}
	}
	prompt := "Fully describe and explain everything about this image, then answer the following question:\n\n" + question
	send := func() (string, error) {
		return env.Vision(prompt, prepared.mime, base64.StdEncoding.EncodeToString(prepared.data))
	}
	answer, err := send()
	if imageSizeError(err) && prepared.encodedSize() > visionResizeTarget {
		prepared, err = resizeVisionImage(prepared, visionResizeTarget)
		if err == nil {
			answer, err = send()
		}
	}
	if err == nil && strings.TrimSpace(answer) == "" {
		answer, err = send()
	}
	if err != nil {
		return visionAnalysisError(err)
	}
	if strings.TrimSpace(answer) == "" {
		answer = "There was a problem with the request and the image could not be analyzed."
	}
	result := map[string]any{"success": true, "analysis": answer}
	if prepared.note != "" {
		result["scale_note"] = prepared.note
		result["analysis"] = fmt.Sprintf("[%s] %s", prepared.note, answer)
	}
	return officialJSONIndent(result)
}

func promptForVision(question string) string {
	return "Fully describe and explain everything about this image, then answer the following question:\n\n" + question
}
