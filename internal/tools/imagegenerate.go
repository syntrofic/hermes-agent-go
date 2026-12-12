package tools

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/fal"
)

const (
	imageGenDefaultAspect = "landscape"
	imageGenDefaultModel  = fal.DefaultModel
)

var imageGenValidAspect = map[string]bool{
	"landscape": true, "square": true, "portrait": true,
}

// Test hooks. Production: imageGenerateHook nil; falQueueBase empty → fal.DefaultQueueBase.
var (
	imageGenerateHook func(prompt, aspect, model string, sourceImages []string) map[string]any
	falQueueBase      string // injectable queue origin for httpxtest
	falSubmitWait     = fal.SubmitAndWait
)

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

func falKeyFromEnv(env Env) string {
	if v := strings.TrimSpace(os.Getenv("FAL_KEY")); v != "" {
		return v
	}
	_ = env
	return ""
}

// ImageGenerate is official image_generate: FAL queue text-to-image (edit leftover).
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
				if s = strings.TrimSpace(s); s != "" {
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

	key := falKeyFromEnv(env)
	if key == "" {
		return imageGenProviderError(imageGenNoBackendMessage(), "ConfigurationError")
	}
	var seedPtr *int
	if args["seed"] != nil {
		s := argInt(args, "seed", 0)
		seedPtr = &s
	}
	var (
		payload  map[string]any
		endpoint = model
		modality = "text"
	)
	if len(sourceImages) > 0 {
		endpoint = fal.DefaultEditEndpoint
		if strings.Contains(model, "/edit") {
			endpoint = model
		} else if model != imageGenDefaultModel && !strings.HasSuffix(model, "/edit") {
			// catalog default: append /edit for known klein; otherwise use DefaultEditEndpoint
			endpoint = fal.DefaultEditEndpoint
		}
		payload = fal.BuildEditPayload(prompt, sourceImages, seedPtr)
		modality = "image"
	} else {
		payload = fal.BuildTextToImagePayload(prompt, aspect, seedPtr)
	}
	base := falQueueBase
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	result, err := falSubmitWait(ctx, endpoint, payload, fal.QueueOpts{
		BaseURL:   base,
		APIKey:    key,
		PollEvery: 50 * time.Millisecond,
		MaxWait:   60 * time.Second,
	})
	if err != nil {
		return imageGenProviderError("Error generating image: "+err.Error(), "APIError")
	}
	images, _ := result["images"].([]any)
	if len(images) == 0 {
		return imageGenProviderError("No images were generated", "APIError")
	}
	first, _ := images[0].(map[string]any)
	if first == nil {
		return imageGenProviderError("No valid image URLs returned from API", "APIError")
	}
	url := strings.TrimSpace(argString(first, "url", ""))
	if url == "" {
		return imageGenProviderError("No valid image URLs returned from API", "APIError")
	}
	return officialJSONIndent(map[string]any{
		"success":  true,
		"image":    url,
		"modality": modality,
		"upscaled": false,
	})
}
