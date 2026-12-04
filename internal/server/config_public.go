package server

import (
	_ "embed"
	"net/http"
)

// Official public GET typography for web_routers.config_env.get_defaults
// and get_schema (PUBLIC_API_PATHS). Bodies are compact official JSON
// (Starlette separators (",", ":"), ensure_ascii=False, no HTML escape).
//
//go:embed testdata/official_config_defaults.json
var officialConfigDefaultsJSON []byte

//go:embed testdata/official_config_schema.json
var officialConfigSchemaJSON []byte

// OfficialCategoryOrder is config_env._CATEGORY_ORDER.
var OfficialCategoryOrder = []string{
	"general", "agent", "terminal", "display", "delegation",
	"memory", "compression", "security", "browser", "voice",
	"tts", "stt", "logging", "discord", "auxiliary",
}

func (s *Server) handleConfigDefaults(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeRawJSON(w, http.StatusOK, officialConfigDefaultsJSON)
}

func (s *Server) handleConfigSchema(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Official get_schema is public but still runs _config_profile_scope:
	// named ?profile= uses official 400/404 typography without a token.
	scope, errStatus, errBody := resolveConfigProfile(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	writeRawJSON(w, http.StatusOK, schemaWithDynamicProviderOptions(scope))
}

func writeRawJSON(w http.ResponseWriter, code int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = w.Write(body)
}
