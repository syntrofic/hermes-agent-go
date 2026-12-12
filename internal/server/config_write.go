package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"gopkg.in/yaml.v3"
)

// Serialize dashboard read-modify-write transactions, including overlapping
// autosaves on separate HTTP connections. Profile selection is request-local.
var dashboardConfigLock = &modelpicker.ConfigLock

func dashboardFileAllowed(path string) bool {
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || (err == nil && info.Mode().IsRegular())
}

func configWriteFailure(w http.ResponseWriter) {
	writeJSON(w, 500, map[string]string{"detail": "Internal server error"})
}

func invalidDashboardField(w http.ResponseWriter, field, kind, msg string) {
	loc := []string{"body"}
	if field != "" {
		loc = append(loc, field)
	}
	// The rejected document may contain secrets. Never echo its values.
	writeJSON(w, 422, map[string]any{"detail": []any{map[string]any{"loc": loc, "type": kind, "msg": msg, "input": nil}}})
}

func dashboardRequest(w http.ResponseWriter, r *http.Request) (*pyval.Map, bool) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8<<20))
	if err != nil {
		writeJSON(w, 413, map[string]string{"detail": "Request body too large"})
		return nil, false
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		invalidDashboardField(w, "", "missing", "Field required")
		return nil, false
	}
	if !json.Valid(raw) || !utf8.Valid(raw) {
		invalidDashboardField(w, "", "json_invalid", "JSON decode error")
		return nil, false
	}
	v, err := pyval.FromJSON(raw)
	body, ok := v.(*pyval.Map)
	if err != nil || !ok {
		invalidDashboardField(w, "", "dict_type", "Input should be a valid dictionary")
		return nil, false
	}
	if p, ok := body.M["profile"]; ok && p != nil {
		if _, ok := p.(string); !ok {
			invalidDashboardField(w, "profile", "string_type", "Input should be a valid string")
			return nil, false
		}
	}
	return body, true
}

func dashboardString(w http.ResponseWriter, body *pyval.Map, field string) (string, bool) {
	v, ok := body.Get(field)
	if !ok {
		invalidDashboardField(w, field, "missing", "Field required")
		return "", false
	}
	s, ok := v.(string)
	if !ok {
		invalidDashboardField(w, field, "string_type", "Input should be a valid string")
	}
	return s, ok
}

func dashboardRequestScope(w http.ResponseWriter, r *http.Request, body *pyval.Map) (dashboardScope, bool) {
	name, _ := cfgGet(body, "profile").(string)
	if name == "" {
		name = r.URL.Query().Get("profile")
	}
	scope, code, resp := resolveDashboardProfile(name, false)
	if resp != nil {
		writeJSON(w, code, resp)
		return dashboardScope{}, false
	}
	return scope, true
}

func (s *Server) handleConfigRaw(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if r.Method == http.MethodPut {
		s.updateDashboardConfig(w, r, true)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	scope, ok := dashboardRequestScope(w, r, nil)
	if !ok {
		return
	}
	path := filepath.Join(scope.Home, "config.yaml")
	if !dashboardFileAllowed(path) {
		configWriteFailure(w)
		return
	}
	b, err := os.ReadFile(path)
	if (err != nil && !os.IsNotExist(err)) || !utf8.Valid(b) {
		configWriteFailure(w)
		return
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
	writeJSON(w, http.StatusOK, map[string]string{"yaml": text, "path": path})
}

func parseDashboardYAML(w http.ResponseWriter, raw string) (*pyval.Map, bool) {
	// First decode with the YAML decoder's alias expansion and duplicate
	// key checks. The ordered value reader alone follows aliases directly.
	d := yaml.NewDecoder(strings.NewReader(raw))
	var anyValue any
	err := d.Decode(&anyValue)
	if (err != nil && err != io.EOF) || (err == nil && d.Decode(&anyValue) != io.EOF) {
		writeJSON(w, 400, map[string]string{"detail": "Invalid YAML: expected one valid document"})
		return nil, false
	}
	v, err := pyval.FromYAML([]byte(raw))
	if err != nil {
		writeJSON(w, 400, map[string]string{"detail": "Invalid YAML: invalid value"})
		return nil, false
	}
	obj, ok := v.(*pyval.Map)
	if !ok {
		writeJSON(w, 400, map[string]string{"detail": "YAML must be a mapping"})
		return nil, false
	}
	return obj, true
}

func (s *Server) updateDashboardConfig(w http.ResponseWriter, r *http.Request, raw bool) {
	body, ok := dashboardRequest(w, r)
	if !ok {
		return
	}
	var incoming *pyval.Map
	var preserveLanguage bool
	if raw {
		text, ok := dashboardString(w, body, "yaml_text")
		if !ok {
			return
		}
		incoming, ok = parseDashboardYAML(w, text)
		if !ok {
			return
		}
	} else {
		if _, ok := body.Get("config"); !ok {
			invalidDashboardField(w, "config", "missing", "Field required")
			return
		}
		incoming, ok = body.M["config"].(*pyval.Map)
		if !ok {
			invalidDashboardField(w, "config", "dict_type", "Input should be a valid dictionary")
			return
		}
		if q := r.URL.Query(); q.Has("preserve_language") {
			var err error
			preserveLanguage, err = parseFastAPIBool(q.Get("preserve_language"))
			if err != nil {
				writeJSON(w, 422, fastapiBoolParse("preserve_language", q.Get("preserve_language")))
				return
			}
		}
	}
	scope, ok := dashboardRequestScope(w, r, body)
	if !ok {
		return
	}
	path := filepath.Join(scope.Home, "config.yaml")
	dashboardConfigLock.Lock()
	defer dashboardConfigLock.Unlock()
	if !dashboardFileAllowed(path) {
		configWriteFailure(w)
		return
	}
	if !raw {
		existing, err := config.LoadUser(path)
		if err != nil {
			configWriteFailure(w)
			return
		}
		denormalizeDashboardModel(existing, incoming)
		incoming = config.DeepMerge(existing, incoming)
		dropCarriedRouteState(existing, incoming)
	}
	if err := config.SaveWebConfig(path, incoming, preserveLanguage); err != nil {
		configWriteFailure(w)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
