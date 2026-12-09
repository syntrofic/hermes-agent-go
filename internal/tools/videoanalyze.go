package tools

import (
	"os"
	"path/filepath"
	"strings"
)

var videoMIMETypes = map[string]string{
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/mov",
	".avi": "video/mp4", ".mkv": "video/mp4", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
}

var videoAnalyzeHook func(videoURL, question string) map[string]any

func videoAnalyzeErr(msg string) string {
	return officialJSON(map[string]any{"error": msg, "success": false})
}

func unsupportedVideoFormat(suffix string) string {
	keys := make([]string, 0, len(videoMIMETypes))
	for k := range videoMIMETypes {
		keys = append(keys, k)
	}
	return "Unsupported video format: '" + suffix + "'. Supported: " + strings.Join(sortedCopy(keys), ", ")
}

// VideoAnalyze validates sources; live aux multimodal call leftover (injectable hook).
func VideoAnalyze(args map[string]any, env Env) string {
	videoURL := strings.TrimSpace(argString(args, "video_url", ""))
	if videoURL == "" {
		return videoAnalyzeErr("video_url is required")
	}
	question := strings.TrimSpace(argString(args, "question", ""))
	if question == "" {
		return videoAnalyzeErr("question is required")
	}
	low := strings.ToLower(videoURL)
	switch {
	case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
		if err := checkVisionHTTP(videoURL); err != "" {
			return videoAnalyzeErr(err)
		}
	default:
		if err := checkVisionLocalPath(videoURL, env); err != "" {
			return videoAnalyzeErr(err)
		}
		candidate := videoURL
		if strings.HasPrefix(strings.ToLower(candidate), "file://") {
			candidate = candidate[len("file://"):]
		}
		resolved := expandPath(candidate, env.Cwd, env.Home)
		suffix := strings.ToLower(filepath.Ext(resolved))
		if _, ok := videoMIMETypes[suffix]; !ok {
			return videoAnalyzeErr(unsupportedVideoFormat(suffix))
		}
		if st, err := os.Stat(resolved); err == nil && st.Size() > 50*1024*1024 {
			return videoAnalyzeErr("Video too large for API: file exceeds 50 MB. Compress or trim the video and retry.")
		}
	}
	if videoAnalyzeHook != nil {
		res := videoAnalyzeHook(videoURL, question)
		if res == nil {
			return videoAnalyzeErr("video backend returned no result")
		}
		if _, ok := res["success"]; !ok {
			res["success"] = false
		}
		return officialJSON(res)
	}
	return videoAnalyzeErr("Video analysis is unavailable: no video-capable aux model configured. " +
		"Set auxiliary.video / AUXILIARY_VIDEO_MODEL and restart.")
}
