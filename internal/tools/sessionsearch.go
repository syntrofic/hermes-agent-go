package tools

import (
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/sessionsearch"
)

// SessionSearch dispatches official session_search against the profile state.db.
func SessionSearch(args map[string]any, env Env) string {
	home := strings.TrimSpace(env.HermesHome)
	if home == "" {
		home = strings.TrimSpace(os.Getenv("HERMES_HOME"))
	}
	return sessionsearch.Search(args, home)
}
