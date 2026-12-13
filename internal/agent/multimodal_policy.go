package agent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	_ "golang.org/x/image/webp"
)

const (
	outboundImageLimit       = 20
	outboundImageHardLimit   = 100
	outboundImageBudgetBytes = 24_000_000
	outboundImageEvictBatch  = 8
	outboundImageFloor       = 3
	manyImageDimensionLimit  = 2000
)

func applyToolImagePolicy(message *chatcompletions.Message, toolName string, allow *bool) {
	if message == nil || len(message.Images) == 0 {
		return
	}
	if allow != nil && !*allow {
		if toolName == "computer_use" || strings.Contains(toolName, "computer_use") {
			payload, _ := json.Marshal(map[string]any{
				"error":        "computer_use returned screenshot/image content, but the active model/provider does not support image input. Switch to a vision-capable model for desktop computer use, or use browser tools for browser tasks.",
				"text_summary": message.ToolSummary,
			})
			message.Content = string(payload)
		} else if message.ToolSummary != "" {
			message.Content = message.ToolSummary
		} else {
			message.Content = "[multimodal tool result]"
		}
		message.Images = nil
	}
}

func toolImageMode(cfg any, providerName, model string) *bool {
	mode := "auto"
	if raw, ok := config.GetNested(cfg, []string{"agent", "image_input_mode"}); ok {
		if text, ok := raw.(string); ok {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "native", "text":
				mode = strings.ToLower(strings.TrimSpace(text))
			}
		}
	}
	allow := mode == "native"
	if mode == "text" {
		return &allow
	}
	if vision, ok := config.GetNested(cfg, []string{"auxiliary", "vision"}); ok {
		if block, ok := vision.(*pyval.Map); ok {
			provider, _ := block.M["provider"].(string)
			visionModel, _ := block.M["model"].(string)
			baseURL, _ := block.M["base_url"].(string)
			explicit := strings.TrimSpace(provider) != "" && !strings.EqualFold(strings.TrimSpace(provider), "auto") || strings.TrimSpace(visionModel) != "" || strings.TrimSpace(baseURL) != ""
			if explicit {
				return &allow
			}
		}
	}
	if raw, ok := config.GetNested(cfg, []string{"model", "supports_vision"}); ok {
		if value, ok := capabilityBool(raw); ok {
			return &value
		}
	}
	providers, _ := config.GetNested(cfg, []string{"providers"})
	if providerMap, ok := providers.(*pyval.Map); ok {
		for _, candidate := range []string{providerName, "custom", strings.TrimPrefix(providerName, "custom:")} {
			value, ok := config.GetNested(providerMap, []string{candidate, "models", model, "supports_vision"})
			if !ok {
				value, ok = config.GetNested(providerMap, []string{candidate, "models", model, "vision"})
			}
			if ok {
				if verdict, ok := capabilityBool(value); ok {
					return &verdict
				}
			}
		}
	}
	// Without a catalog probe, unknown OpenAI-compatible routes retain the
	// existing native behavior. Explicit false/text remains authoritative.
	return nil
}

func capabilityBool(raw any) (bool, bool) {
	switch value := raw.(type) {
	case bool:
		return value, true
	case int:
		if value == 0 || value == 1 {
			return value == 1, true
		}
	case int64:
		if value == 0 || value == 1 {
			return value == 1, true
		}
	case float64:
		if value == 0 || value == 1 {
			return value == 1, true
		}
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "true", "yes", "on", "1":
			return true, true
		case "false", "no", "off", "0":
			return false, true
		}
	}
	return false, false
}

// EvictStaleOutboundToolImages bounds image blocks on a per-request copy.
// Canonical messages keep their images so a later resume can replay them.
func EvictStaleOutboundToolImages(messages []chatcompletions.Message) int {
	if len(messages) == 0 {
		return 0
	}
	carriers := make([]int, 0)
	carrierBytes := make([]int, 0)
	reservedBlocks := 0
	reservedBytes := 0
	allSafe := true
	for i := len(messages) - 1; i >= 0; i-- {
		msg := messages[i]
		if len(msg.Images) == 0 {
			continue
		}
		blocks, bytes := toolImageUsage(msg.Images)
		if !imagesWithinManyImageLimit(msg.Images) {
			allSafe = false
		}
		if msg.Role == "tool" {
			carriers = append(carriers, len(msg.Images))
			carrierBytes = append(carrierBytes, bytes)
		} else {
			reservedBlocks += blocks
			reservedBytes += bytes
		}
	}
	if len(carriers) == 0 {
		return 0
	}
	limit := outboundImageLimit
	if allSafe {
		limit = outboundImageHardLimit
	}
	retire := outboundImageRetireCount(carriers, reservedBlocks, carrierBytes, reservedBytes, limit)
	if retire == 0 {
		return 0
	}
	indexes := toolCarrierIndexes(messages)
	pruned := 0
	for _, carrier := range indexes[len(indexes)-retire:] {
		msg := &messages[carrier]
		if msg.ToolSummary == "" {
			continue
		}
		msg.Content = fmt.Sprintf("[screenshot removed] %s", truncateRunes(msg.ToolSummary, 200))
		msg.Images = nil
		pruned++
	}
	return pruned
}

func toolCarrierIndexes(messages []chatcompletions.Message) []int {
	indexes := make([]int, 0)
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].Role == "tool" && len(messages[i].Images) > 0 {
			indexes = append(indexes, i)
		}
	}
	return indexes
}

func toolImageUsage(images []chatcompletions.Image) (blocks, bytes int) {
	for _, img := range images {
		blocks++
		bytes += len(img.Base64)
	}
	return blocks, bytes
}

func imagesWithinManyImageLimit(images []chatcompletions.Image) bool {
	for _, img := range images {
		raw, err := base64.StdEncoding.DecodeString(img.Base64)
		if err != nil {
			return false
		}
		config, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil || max(config.Width, config.Height) > manyImageDimensionLimit {
			return false
		}
	}
	return true
}

func outboundImageRetireCount(carriers []int, reservedBlocks int, carrierBytes []int, reservedBytes, limit int) int {
	total := len(carriers)
	if total == 0 {
		return 0
	}
	blocksKept := make([]int, total+1)
	bytesKept := make([]int, total+1)
	for i := range carriers {
		blocksKept[i+1] = blocksKept[i] + carriers[i]
		bytesKept[i+1] = bytesKept[i] + carrierBytes[i]
	}
	fits := func(kept int) bool {
		return reservedBlocks+blocksKept[kept] <= limit && reservedBytes+bytesKept[kept] <= outboundImageBudgetBytes
	}
	if fits(total) {
		return 0
	}
	floor := min(outboundImageFloor, total)
	if !fits(0) && reservedBytes+bytesKept[floor] <= outboundImageBudgetBytes {
		byteWindow := floor
		for k := floor; k <= total; k++ {
			if reservedBytes+bytesKept[k] <= outboundImageBudgetBytes {
				byteWindow = k
			}
		}
		quantum := max(1, min(outboundImageEvictBatch, byteWindow-floor+1))
		excess := total - floor
		return excess - excess%quantum
	}
	window := 0
	for k := 0; k <= total; k++ {
		if fits(k) {
			window = k
		}
	}
	quantum := max(1, min(outboundImageEvictBatch, window-floor))
	for retire := quantum; retire < total; retire += quantum {
		if fits(total - retire) {
			return retire
		}
	}
	return total
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	return string(runes[:limit])
}
