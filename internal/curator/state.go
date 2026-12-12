package curator

import (
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func stateFile() string { return filepath.Join(skillsDir(), ".curator_state") }

var stateKeys = []string{"last_run_at", "last_run_duration_seconds", "last_run_summary",
	"last_run_summary_shown_at", "last_report_path", "paused", "run_count"}

// LoadState is agent.curator.load_state.
func LoadState() *pyval.Map {
	base := m("last_run_at", nil, "last_run_duration_seconds", nil, "last_run_summary", nil,
		"last_run_summary_shown_at", nil, "last_report_path", nil, "paused", false, "run_count", int64(0))
	b, err := os.ReadFile(stateFile())
	if err != nil {
		return base
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	if !utf8.ValidString(text) {
		return base
	}
	v, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return base
	}
	data, ok := v.(*pyval.Map)
	if !ok {
		return base
	}
	known := map[string]bool{}
	for _, k := range stateKeys {
		known[k] = true
	}
	for _, k := range data.Keys {
		if known[k] || strings.HasPrefix(k, "_") {
			base.Set(k, data.M[k])
		}
	}
	return base
}

// SaveState is agent.curator.save_state (atomic_json_write indent=2 sort_keys).
func SaveState(data *pyval.Map) { _ = atomicJSONWrite(stateFile(), data) }

// SetPaused is set_paused.
func SetPaused(paused bool) {
	st := LoadState()
	st.Set("paused", paused)
	SaveState(st)
}

func IsPaused() bool { return truthy(mget(LoadState(), "paused")) }
