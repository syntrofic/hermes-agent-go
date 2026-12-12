package personality

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestResolveEphemeralMatchesOfficialOracle(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", "personality_ephemeral.json"))
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Cases []struct {
			Name      string         `json:"name"`
			Cfg       map[string]any `json:"cfg"`
			Ephemeral string         `json:"ephemeral"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) == 0 {
		t.Fatal("empty suite")
	}
	for _, tc := range suite.Cases {
		tc := tc
		t.Run(tc.Name, func(t *testing.T) {
			got := ResolveEphemeral(mapToPy(tc.Cfg))
			if got != tc.Ephemeral {
				t.Fatalf("ResolveEphemeral=%q want %q", got, tc.Ephemeral)
			}
		})
	}
}

func TestApplyEphemeralJoin(t *testing.T) {
	if ApplyEphemeral("base", "") != "base" {
		t.Fatal("empty ephemeral must leave base")
	}
	if ApplyEphemeral("base", "overlay") != "base\n\noverlay" {
		t.Fatalf("got %q", ApplyEphemeral("base", "overlay"))
	}
	// Official strip() only trims ends; an internal blank line from base's trailing newline is kept.
	if ApplyEphemeral("base\n", "overlay") != "base\n\n\noverlay" {
		t.Fatalf("trim join: %q", ApplyEphemeral("base\n", "overlay"))
	}
}

func TestSessionEphemeralEnvWins(t *testing.T) {
	t.Setenv("HERMES_EPHEMERAL_SYSTEM_PROMPT", "from-env")
	cfg := mapToPy(map[string]any{"display": map[string]any{"personality": "helpful"}})
	if got := SessionEphemeral(cfg); got != "from-env" {
		t.Fatalf("got %q", got)
	}
	t.Setenv("HERMES_EPHEMERAL_SYSTEM_PROMPT", "")
	if got := SessionEphemeral(cfg); got != "You are a helpful, friendly AI assistant." {
		t.Fatalf("empty env falls through: %q", got)
	}
}

func mapToPy(m map[string]any) *pyval.Map {
	if m == nil {
		return pyval.NewMap()
	}
	out := pyval.NewMap()
	for k, v := range m {
		out.Set(k, convertAny(v))
	}
	return out
}

func convertAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return mapToPy(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = convertAny(e)
		}
		return out
	default:
		return x
	}
}
