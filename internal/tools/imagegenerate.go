package tools

import (
	"os"
	"strings"
)

const (
	imageGenDefaultAspect = "landscape"
	imageGenDefaultModel  = "fal-ai/flux-2/klein/9b"
)

var imageGenValidAspect = map[string]bool{
	"landscape": true, "square": true, "portrait": true,
}

// Test hook: production stays nil (no live FAL). Receives prompt, aspect, model id.
var imageGenerateHook func(prompt, aspect, model string, sourceImages []string) map[string]any

func imageGenProviderError(err, errType string) string {
	return officialJSONIndent(map[string]any{
		"success": false, "image": nil, "error": err, "error_type": errType,
	})
}

func imageGenNoBackendMessage() string {
	lines := []string{
		"Image generation is unavailable in this environment.",
		"",
		"Missing requirements:",
		"  - FAL_KEY environment variable is not set",
		"",
		"To enable image generation, do one of:",
		"  1. Get a free API key at https://fal.ai and set FAL_KEY=<your-key> (then restart the session)",
		"  3. Configure a different image_gen provider via `hermes tools` → Image Generation " +
			"(run `hermes plugins list` to see installed backends)",
	}
	return strings.Join(lines, "\n")
}

func falKeyConfigured(env Env) bool {
	if v := strings.TrimSpace(os.Getenv("FAL_KEY")); v != "" {
		return true
	}
	// Profile .env is not auto-loaded here; Env.HermesHome/.env left for a later dotenv port.
	_ = env
	return false
}

// ImageGenerate is official image_generate (FAL text-to-image / edit gate + injectable backend).
func ImageGenerate(args map[string]any, env Env) string {
	prompt := strings.TrimSpace(argString(args, "prompt", ""))
	if prompt == "" {
		return imageGenProviderError("prompt is required", "ValidationError")
	}
	aspect := strings.TrimSpace(strings.ToLower(argString(args, "aspect_ratio", imageGenDefaultAspect)))
	if aspect == "" {
		aspect = imageGenDefaultAspect
	}
	if !imageGenValidAspect[aspect] {
		return imageGenProviderError(
			"aspect_ratio must be one of: landscape, square, portrait",
			"ValidationError",
		)
	}
	model := strings.TrimSpace(argString(args, "fal_model", ""))
	if model == "" {
		model = imageGenDefaultModel
	}

	var sourceImages []string
	if u := strings.TrimSpace(argString(args, "image_url", "")); u != "" {
		sourceImages = append(sourceImages, u)
	}
	if raw, ok := args["reference_image_urls"]; ok {
		switch t := raw.(type) {
		case []any:
			for _, item := range t {
				s := strings.TrimSpace(argString(map[string]any{"u": item}, "u", ""))
				if s != "" {
					sourceImages = append(sourceImages, s)
				}
			}
		case []string:
			for _, s := range t {
				s = strings.TrimSpace(s)
				if s != "" {
					sourceImages = append(sourceImages, s)
				}
			}
		}
	}

	if imageGenerateHook != nil {
		res := imageGenerateHook(prompt, aspect, model, sourceImages)
		if res == nil {
			return imageGenProviderError("image backend returned no result", "provider_contract")
		}
		if _, ok := res["success"]; !ok {
			res["success"] = false
		}
		if _, ok := res["image"]; !ok {
			res["image"] = nil
		}
		return officialJSONIndent(res)
	}

	if !falKeyConfigured(env) {
		return imageGenProviderError(imageGenNoBackendMessage(), "ConfigurationError")
	}
	// Live FAL queue client is leftover (needs fal SDK / queue poll). Surface the same
	// configuration path rather than inventing a partial HTTP client.
	return imageGenProviderError(
		"FAL_KEY is set but the Go FAL queue client is not ported yet; use the injectable backend hook in tests or hermes plugins.",
		"NotImplementedError",
	)
}
