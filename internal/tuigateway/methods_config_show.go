package tuigateway

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("config.show", configShow) }

func configShow(c Conn, id any, params map[string]any) any {
	if bad := RejectExtra(id, "config.show", params, "profile"); bad != nil {
		return bad
	}
	profile, cfg, err := configForRPCProfile(c, params["profile"])
	if err != nil {
		return Err(id, 5030, err.Error())
	}
	model, _ := configModel(cfg)
	baseURL := configBaseURL(profile, cfg)
	apiKey := configAPIKey(profile, cfg)
	masked := "(not set)"
	if len([]rune(apiKey)) > 4 {
		runes := []rune(apiKey)
		masked = "****" + string(runes[len(runes)-4:])
	}
	agent := mapSection(cfg, "agent")
	maxTurns := configTurnLimit(agent["max_turns"], cfg.M["max_turns"])
	sections := []any{
		map[string]any{"title": "Model", "rows": [][]string{
			{"Model", model}, {"Base URL", baseURLOrDefault(baseURL)}, {"API Key", masked},
		}},
		map[string]any{"title": "Agent", "rows": [][]string{
			{"Max Turns", maxTurns}, {"Toolsets", configToolsets(cfg)}, {"Verbose", pyval.Str(cfg.M["verbose"])},
		}},
		map[string]any{"title": "Environment", "rows": [][]string{
			{"Working Dir", currentWorkingDir()}, {"Config File", filepath.Join(profile, "config.yaml")},
		}},
	}
	return OK(id, map[string]any{"sections": sections})
}

func configBaseURL(profile string, cfg *pyval.Map) string {
	isDefault := filepath.Base(filepath.Dir(profile)) != "profiles"
	value, _ := dotenv.ParseFile(filepath.Join(profile, ".env"))["HERMES_BASE_URL"]
	if strings.TrimSpace(value) == "" && isDefault {
		value = os.Getenv("HERMES_BASE_URL")
	}
	if strings.TrimSpace(value) == "" {
		if model, ok := cfg.M["model"].(*pyval.Map); ok {
			value = strOrEmpty(model.M["base_url"])
		}
	}
	if strings.TrimSpace(value) == "" {
		value = strOrEmpty(cfg.M["base_url"])
	}
	return strings.TrimSpace(value)
}

func configAPIKey(profile string, cfg *pyval.Map) string {
	isDefault := filepath.Base(filepath.Dir(profile)) != "profiles"
	value, _ := dotenv.ParseFile(filepath.Join(profile, ".env"))["HERMES_API_KEY"]
	if value == "" && isDefault {
		value = os.Getenv("HERMES_API_KEY")
	}
	if value == "" {
		value = strOrEmpty(cfg.M["api_key"])
	}
	return value
}

func baseURLOrDefault(value string) string {
	if value == "" {
		return "(default)"
	}
	return value
}

func configTurnLimit(values ...any) string {
	if override := strings.TrimSpace(os.Getenv("HERMES_TUI_MAX_TURNS")); override != "" {
		if n, err := strconv.Atoi(override); err == nil && n > 0 {
			return pyval.Str(n)
		}
	}
	for _, value := range values {
		if value == nil {
			continue
		}
		switch number := value.(type) {
		case int:
			if number > 0 {
				return pyval.Str(number)
			}
		case int64:
			if number > 0 {
				return pyval.Str(number)
			}
		case float64:
			if number > 0 {
				return pyval.Str(number)
			}
		case string:
			switch strings.ToLower(strings.TrimSpace(number)) {
			case "", "none", "unlimited", "0", "null":
				return "unlimited"
			default:
				return strings.TrimSpace(number)
			}
		}
	}
	return "unlimited"
}

func configToolsets(cfg *pyval.Map) string {
	values, _ := cfg.M["enabled_toolsets"].([]any)
	if len(values) == 0 {
		return "all"
	}
	words := make([]string, 0, len(values))
	for _, value := range values {
		if word := strings.TrimSpace(strOrEmpty(value)); word != "" {
			words = append(words, word)
		}
	}
	if len(words) == 0 {
		return "all"
	}
	return strings.Join(words, ", ")
}

func currentWorkingDir() string {
	cwd, _ := os.Getwd()
	return cwd
}
