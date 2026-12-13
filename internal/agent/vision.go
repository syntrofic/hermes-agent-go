package agent

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

// bindVision keeps the auxiliary model on this turn's credential route,
// unless the active profile explicitly selects a separate vision provider.
// The tool supplies vetted bytes and a prompt. It cannot pick a destination.
func bindVision(ctx context.Context, r resolved, opts OneshotOpts) tools.VisionAnalyzer {
	main := provider.Runtime{Provider: opts.Provider, Model: r.Model, APIMode: r.APIMode, Native: r.Native, BaseURL: r.BaseURL, APIKey: r.APIKey, Headers: r.Headers}
	return func(prompt, mime, encoded string) (string, error) {
		block := auxclient.LoadTask("vision")
		if block.Model == "" {
			block.Model = strings.TrimSpace(os.Getenv("AUXILIARY_VISION_MODEL"))
		}
		if block.BaseURL == "" {
			block.BaseURL = strings.TrimSpace(os.Getenv("AUXILIARY_VISION_BASE_URL"))
		}
		if block.APIKey == "" {
			block.APIKey = strings.TrimSpace(os.Getenv("AUXILIARY_VISION_API_KEY"))
		}
		if block.TimeoutSec <= 0 {
			block.TimeoutSec = 120
		}
		temp := .1
		if block.Raw != nil {
			switch v := block.Raw.M["temperature"].(type) {
			case float64:
				temp = v
			case int64:
				temp = float64(v)
			case string:
				if n, err := strconv.ParseFloat(v, 64); err == nil {
					temp = n
				}
			}
		}
		request := auxclient.CallOpts{
			ResolveOpts: auxclient.ResolveOpts{Task: "vision", TaskBlock: &block, Main: &main},
			Messages:    []chatcompletions.Message{{Role: "user", Content: prompt, Images: []chatcompletions.Image{{MIME: mime, Base64: encoded}}}},
			Temperature: &temp,
			Timeout:     time.Duration(block.TimeoutSec * float64(time.Second)),
		}
		if opts.Client != nil && block.BaseURL == "" && (block.Provider == "" || block.Provider == "auto") {
			request.Client = opts.Client
		}
		result, err := auxclient.CallWithRecovery(ctx, request)
		return result.Content, err
	}
}

// bindNativeVision routes validated pixels back into the main conversation as
// a multimodal tool result. It never calls the auxiliary vision model.
func bindNativeVision() tools.VisionAnalyzer {
	return func(prompt, mime, encoded string) (string, error) {
		text := "Image loaded into your context — you can see it natively now. Use your built-in vision to answer the user."
		if strings.TrimSpace(prompt) != "" {
			text += "\n\nQuestion: " + strings.TrimSpace(prompt)
		}
		return chatcompletions.EncodeMultimodalToolResult(text, []chatcompletions.Image{{MIME: mime, Base64: encoded}}), nil
	}
}
