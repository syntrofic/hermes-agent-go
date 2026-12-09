package tools

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/videoanalyze"
)

var videoMIMETypes = map[string]string{
	".mp4": "video/mp4", ".webm": "video/webm", ".mov": "video/mov",
	".avi": "video/mp4", ".mkv": "video/mp4", ".mpeg": "video/mpeg", ".mpg": "video/mpeg",
}

const maxVideoBase64Bytes = 50 * 1024 * 1024

var (
	videoAnalyzeHook func(videoURL, question string) map[string]any
	// videoAnalyzeAux overrides videoanalyze.Analyze (tests point at httpxtest).
	videoAnalyzeAux = videoanalyze.Analyze
	// videoAuxBaseURL / videoAuxAPIKey / videoAuxModel are injectable route overrides.
	videoAuxBaseURL string
	videoAuxAPIKey  string
	videoAuxModel   string
)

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

func videoFullPrompt(question string) string {
	return "Fully describe and explain everything happening in this video, " +
		"including visual content, motion, audio cues, text overlays, and scene " +
		"transitions. Then answer the following question:\n\n" + question
}

func resolveVideoDataURL(videoURL string, env Env) (dataURL string, errMsg string) {
	low := strings.ToLower(videoURL)
	switch {
	case strings.HasPrefix(low, "data:"):
		return videoURL, ""
	case strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://"):
		if err := checkVisionHTTP(videoURL); err != "" {
			return "", err
		}
		return videoURL, ""
	default:
		if err := checkVisionLocalPath(videoURL, env); err != "" {
			return "", err
		}
		candidate := videoURL
		if strings.HasPrefix(strings.ToLower(candidate), "file://") {
			candidate = candidate[len("file://"):]
		}
		resolved := expandPath(candidate, env.Cwd, env.Home)
		suffix := strings.ToLower(filepath.Ext(resolved))
		mime, ok := videoMIMETypes[suffix]
		if !ok {
			return "", unsupportedVideoFormat(suffix)
		}
		st, err := os.Stat(resolved)
		if err != nil {
			return "", err.Error()
		}
		if st.Size() > maxVideoBase64Bytes {
			return "", "Video too large for API: file exceeds 50 MB. Compress or trim the video and retry."
		}
		raw, err := os.ReadFile(resolved)
		if err != nil {
			return "", err.Error()
		}
		enc := base64.StdEncoding.EncodeToString(raw)
		if len(enc) > maxVideoBase64Bytes {
			return "", "Video too large for API: base64 payload exceeds 50 MB. Compress or trim the video and retry."
		}
		return "data:" + mime + ";base64," + enc, ""
	}
}

func resolveVideoAuxRoute(env Env) (base, key, model string) {
	base = strings.TrimSpace(videoAuxBaseURL)
	key = strings.TrimSpace(videoAuxAPIKey)
	model = strings.TrimSpace(videoAuxModel)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("AUXILIARY_VIDEO_API_KEY"))
	}
	if key == "" {
		key = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	}
	if base == "" {
		base = strings.TrimSpace(os.Getenv("AUXILIARY_VIDEO_BASE_URL"))
	}
	if base == "" {
		base = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	}
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	if model == "" {
		model = strings.TrimSpace(os.Getenv("AUXILIARY_VIDEO_MODEL"))
	}
	if model == "" {
		model = strings.TrimSpace(os.Getenv("AUXILIARY_VISION_MODEL"))
	}
	_ = env
	return base, key, model
}

// VideoAnalyze validates the source then runs the aux multimodal completion.
func VideoAnalyze(args map[string]any, env Env) string {
	videoURL := strings.TrimSpace(argString(args, "video_url", ""))
	if videoURL == "" {
		return videoAnalyzeErr("video_url is required")
	}
	question := strings.TrimSpace(argString(args, "question", ""))
	if question == "" {
		return videoAnalyzeErr("question is required")
	}
	dataURL, errMsg := resolveVideoDataURL(videoURL, env)
	if errMsg != "" {
		return videoAnalyzeErr(errMsg)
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
	base, key, model := resolveVideoAuxRoute(env)
	if key == "" {
		return videoAnalyzeErr("Video analysis is unavailable: no video-capable aux model configured. " +
			"Set AUXILIARY_VIDEO_MODEL / OPENAI_API_KEY (or AUXILIARY_VIDEO_API_KEY) and restart.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	analysis, err := videoAnalyzeAux(ctx, videoanalyze.Opts{
		BaseURL: base, APIKey: key, Model: model,
		Prompt: videoFullPrompt(question), VideoURL: dataURL,
	})
	if err != nil {
		return videoAnalyzeErr("Video analysis failed: " + err.Error())
	}
	return officialJSON(map[string]any{"success": true, "analysis": analysis})
}
