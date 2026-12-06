package tools

import (
	"strings"
)

var videoGenAspect = map[string]bool{
	"16:9": true, "9:16": true, "1:1": true, "4:3": true, "3:4": true,
	"3:2": true, "2:3": true, "21:9": true,
}

var videoGenResolution = map[string]bool{
	"480p": true, "540p": true, "720p": true, "768p": true, "1080p": true,
}

const (
	videoGenDefaultAspect     = "16:9"
	videoGenDefaultResolution = "720p"
)

// Test hook: production stays nil (no in-tree video provider).
var videoGenerateHook func(prompt, aspect, resolution string, duration int, imageURL string, refs []string) map[string]any

func videoGenErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

// VideoGenerate is official video_generate (arg gate + injectable plugin backend).
func VideoGenerate(args map[string]any, env Env) string {
	_ = env
	if _, hasOp := args["operation"]; hasOp {
		return videoGenErr("video_generate only supports text-to-video, image-to-video, and " +
			"reference-to-video; use a provider-specific tool for video edit/extend")
	}
	if _, hasVU := args["video_url"]; hasVU {
		return videoGenErr("video_generate only supports text-to-video, image-to-video, and " +
			"reference-to-video; use a provider-specific tool for video edit/extend")
	}
	prompt := strings.TrimSpace(argString(args, "prompt", ""))
	if prompt == "" {
		return videoGenErr("prompt is required for video generation")
	}
	aspect := strings.TrimSpace(argString(args, "aspect_ratio", videoGenDefaultAspect))
	if aspect == "" {
		aspect = videoGenDefaultAspect
	}
	if !videoGenAspect[aspect] {
		return videoGenErr("aspect_ratio must be one of the common ratios (16:9, 9:16, 1:1, …)")
	}
	resolution := strings.TrimSpace(argString(args, "resolution", videoGenDefaultResolution))
	if resolution == "" {
		resolution = videoGenDefaultResolution
	}
	if !videoGenResolution[resolution] {
		return videoGenErr("resolution must be one of: 480p, 540p, 720p, 768p, 1080p")
	}
	duration := 0
	if args["duration"] != nil {
		duration = argInt(args, "duration", 0)
		if duration < 0 {
			return videoGenErr("duration must be non-negative")
		}
	}
	imageURL := strings.TrimSpace(argString(args, "image_url", ""))
	var refs []string
	if raw, ok := args["reference_image_urls"]; ok {
		switch t := raw.(type) {
		case []any:
			for _, item := range t {
				s := strings.TrimSpace(argString(map[string]any{"u": item}, "u", ""))
				if s != "" {
					refs = append(refs, s)
				}
			}
		case []string:
			for _, s := range t {
				if s = strings.TrimSpace(s); s != "" {
					refs = append(refs, s)
				}
			}
		}
	}

	if videoGenerateHook != nil {
		res := videoGenerateHook(prompt, aspect, resolution, duration, imageURL, refs)
		if res == nil {
			return videoGenErr("video provider returned no result")
		}
		if _, ok := res["success"]; !ok {
			res["success"] = false
		}
		return officialJSON(res)
	}
	return videoGenErr("Video generation is unavailable: no video_gen provider configured. " +
		"Enable a plugin under plugins/video_gen/ and select it via `hermes tools` → Video Generation.")
}
