package server

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official token-gated GET /api/config typography (web_routers.config_env.get_config).
// Not in PUBLIC_API_PATHS. POST/PUT stay unimplemented so a serve cannot write
// config or trigger a model. Official GET does not apply redact_config_value
// (a dashboard PUT round-trip sends this body back); tests must use TESTONLY
// fixtures and must not print credential-shaped values.

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	includeDefaults, errStatus, errBody := parseIncludeDefaults(r)
	if errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	if errStatus, errBody := refuseOtherProfile(r); errBody != nil {
		writeJSON(w, errStatus, errBody)
		return
	}
	path := home.ConfigPath()
	var raw *pyval.Map
	if includeDefaults {
		cfg, err := config.Load(path)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
			return
		}
		raw = cfg
	} else {
		cfg, err := config.LoadUser(path)
		if err != nil {
			// Official read_raw_config is fail-open: missing/unparseable -> {}.
			cfg = pyval.NewMap()
		}
		raw = cfg
	}
	body, err := compactJSON(config.StripInternalKeys(config.NormalizeForWeb(raw)))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"detail": "Internal server error"})
		return
	}
	writeRawJSON(w, http.StatusOK, body)
}

func parseIncludeDefaults(r *http.Request) (bool, int, any) {
	q := r.URL.Query()
	raw, ok := q["include_defaults"]
	if !ok || len(raw) == 0 || raw[0] == "" {
		if ok && len(raw) > 0 && raw[0] == "" {
			return false, http.StatusUnprocessableEntity, fastapiBoolParse("include_defaults", raw[0])
		}
		return true, 0, nil
	}
	v, err := parseFastAPIBool(raw[0])
	if err != nil {
		return false, http.StatusUnprocessableEntity, fastapiBoolParse("include_defaults", raw[0])
	}
	return v, 0, nil
}

func parseFastAPIBool(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "1", "true", "t", "yes", "y", "on":
		return true, nil
	case "0", "false", "f", "no", "n", "off":
		return false, nil
	default:
		return false, fmt.Errorf("bool")
	}
}

func fastapiBoolParse(field, input string) map[string]any {
	return map[string]any{
		"detail": []any{
			map[string]any{
				"type":  "bool_parsing",
				"loc":   []any{"query", field},
				"msg":   "Input should be a valid boolean, unable to interpret input",
				"input": input,
			},
		},
	}
}

func fastapiMissing(field string) map[string]any {
	return map[string]any{
		"detail": []any{
			map[string]any{
				"type":  "missing",
				"loc":   []any{"query", field},
				"msg":   "Field required",
				"input": nil,
			},
		},
	}
}

// refuseOtherProfile keeps this slice on the process HERMES_HOME.
// Official None/""/"current" are the current profile; serving another
// profile's home is leftover (must not read a real ~/.hermes).
func refuseOtherProfile(r *http.Request) (int, any) {
	name := strings.TrimSpace(r.URL.Query().Get("profile"))
	if name == "" || strings.EqualFold(name, "current") {
		return 0, nil
	}
	return http.StatusNotFound, map[string]string{"detail": "Profile '" + name + "' does not exist."}
}

func compactJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	if err := writeCompact(&b, v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func writeCompact(w *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		w.WriteString("null")
	case bool:
		if x {
			w.WriteString("true")
		} else {
			w.WriteString("false")
		}
	case int:
		w.WriteString(strconv.Itoa(x))
	case int32:
		w.WriteString(strconv.FormatInt(int64(x), 10))
	case int64:
		w.WriteString(strconv.FormatInt(x, 10))
	case float64:
		w.WriteString(strconv.FormatFloat(x, 'g', -1, 64))
	case string:
		writeJSONString(w, x)
	case *pyval.Map:
		w.WriteByte('{')
		for i, k := range x.Keys {
			if i > 0 {
				w.WriteByte(',')
			}
			writeJSONString(w, k)
			w.WriteByte(':')
			if err := writeCompact(w, x.M[k]); err != nil {
				return err
			}
		}
		w.WriteByte('}')
	case []any:
		w.WriteByte('[')
		for i, e := range x {
			if i > 0 {
				w.WriteByte(',')
			}
			if err := writeCompact(w, e); err != nil {
				return err
			}
		}
		w.WriteByte(']')
	default:
		return fmt.Errorf("unsupported JSON value %T", v)
	}
	return nil
}

func writeJSONString(w *bytes.Buffer, s string) {
	w.WriteByte('"')
	for i, r := range s {
		switch r {
		case '"':
			w.WriteString(`\"`)
		case '\\':
			w.WriteString(`\\`)
		case '\n':
			w.WriteString(`\n`)
		case '\r':
			w.WriteString(`\r`)
		case '\t':
			w.WriteString(`\t`)
		case '\b':
			w.WriteString(`\b`)
		case '\f':
			w.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(w, `\u%04x`, r)
			} else if r == utf8.RuneError {
				_, size := utf8.DecodeRuneInString(s[i:])
				if size == 1 {
					w.WriteString(`\ufffd`)
				} else {
					w.WriteRune(r)
				}
			} else {
				w.WriteRune(r)
			}
		}
		_ = i
	}
	w.WriteByte('"')
}

var _ io.Writer = (*bytes.Buffer)(nil)
