package tools

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/imageutil"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func resolveVisionEmbedTargetBytes(cfg any) int {
	return imageutil.ResolveEmbedTargetBytes(cfg)
}

func nonNegativeInteger(raw any) (int, bool) {
	switch value := raw.(type) {
	case int:
		return value, value >= 0
	case int64:
		return int(value), value >= 0 && int64(int(value)) == value
	case float64:
		n := int(value)
		return n, value >= 0 && float64(n) == value
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return 0, false
		}
		var n int
		if _, err := fmt.Sscanf(text, "%d", &n); err == nil && n >= 0 && fmt.Sprint(n) == text {
			return n, true
		}
	}
	return 0, false
}

func visionSourceKey(mime string, raw []byte) string {
	sum := sha256.Sum256(raw)
	return strings.ToLower(strings.TrimSpace(mime)) + ":" + base64.StdEncoding.EncodeToString(sum[:])
}

// ReserveVisionEmbed reserves one per-session native embed. A zero cap means
// unlimited. The reservation is returned so failed envelope construction can
// release its slot.
func ReserveVisionEmbed(profileHome, sessionID, source string, cfg any, delegated bool) (func(), string) {
	return reserveVisionEmbed(profileHome, sessionID, source, cfg, delegated, nil)
}

func reserveVisionEmbed(profileHome, sessionID, source string, cfg any, delegated bool, override *int) (func(), string) {
	if override == nil {
		return imageutil.ReserveEmbed(profileHome, sessionID, source, cfg, delegated)
	}
	cap := 0
	if raw, ok := config.GetNested(cfg, []string{"vision", "max_calls_per_image"}); ok && raw != nil {
		if value, ok := nonNegativeInteger(raw); ok {
			cap = value
		}
	}
	cap = *override
	return imageutil.ReserveEmbed(profileHome, sessionID, source, map[string]any{"vision": map[string]any{"max_calls_per_image": cap}}, false)
}

func loadVisionHistoryConfig(env Env) (string, any) {
	profileHome := env.HermesHome
	if profileHome == "" {
		profileHome = home.Dir()
	}
	cfg, _ := config.LoadUser(filepath.Join(profileHome, "config.yaml"))
	if cfg == nil {
		cfg = pyval.NewMap()
	}
	return profileHome, cfg
}
