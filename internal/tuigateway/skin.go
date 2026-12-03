package tuigateway

import (
	"encoding/json"

	_ "embed"
)

// officialDefaultSkinJSON is the official v0.23.6 skin_payload() for the
// built-in "default" skin (empty config, display.skin unset). Exported by
// hermes_cli.skin_engine + tui_gateway.change_watcher.skin_payload.
//
//go:embed testdata/official_default_skin.json
var officialDefaultSkinJSON []byte

// SkinPayload is official resolve_skin()/skin_payload() typography for
// gateway.ready and skin.changed. Only these keys are on the wire; spinner,
// description, and tool_emojis stay off it.
type SkinPayload struct {
	Name        string            `json:"name"`
	Colors      map[string]string `json:"colors"`
	LightColors map[string]string `json:"light_colors"`
	DarkColors  map[string]string `json:"dark_colors"`
	Branding    map[string]string `json:"branding"`
	BannerLogo  string            `json:"banner_logo"`
	BannerHero  string            `json:"banner_hero"`
	ToolPrefix  string            `json:"tool_prefix"`
	HelpHeader  string            `json:"help_header"`
	CustomCSS   string            `json:"customCSS"`
}

// DefaultSkin is official default-theme typography used when the skin engine
// succeeds with no display.skin override. A broken payload fails soft to the
// official empty object (skin_payload's except path), never a partial invented
// palette. Theme switching and user skin YAML are leftover.
func DefaultSkin() SkinPayload {
	var s SkinPayload
	if err := json.Unmarshal(officialDefaultSkinJSON, &s); err != nil {
		return emptySkin()
	}
	return normalizeSkin(s)
}

func emptySkin() SkinPayload {
	return SkinPayload{
		Colors:      map[string]string{},
		LightColors: map[string]string{},
		DarkColors:  map[string]string{},
		Branding:    map[string]string{},
	}
}

func normalizeSkin(s SkinPayload) SkinPayload {
	if s.Colors == nil {
		s.Colors = map[string]string{}
	}
	if s.LightColors == nil {
		s.LightColors = map[string]string{}
	}
	if s.DarkColors == nil {
		s.DarkColors = map[string]string{}
	}
	if s.Branding == nil {
		s.Branding = map[string]string{}
	}
	return s
}

// SkinMap is the JSON object form of a SkinPayload (tests / DeepEqual).
func SkinMap(s SkinPayload) map[string]any {
	s = normalizeSkin(s)
	raw, err := json.Marshal(s)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{}
	}
	return out
}
