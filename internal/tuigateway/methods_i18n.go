package tuigateway

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/locales"
)

func init() {
	Register("i18n.languages", localeRPC(false))
	Register("i18n.catalog", localeRPC(true))
}
func localeRPC(messages bool) Handler {
	return func(c Conn, rid any, p map[string]any) any {
		name := strings.TrimSpace(strOrEmpty(p["profile"]))
		root, ok := projectHome(name)
		if !ok {
			return Err(rid, 4064, fmt.Sprintf("profile '%s' not found", name))
		}
		if (c.OwnerCapabilities != nil || !c.LocalOperator) && filepath.Clean(root) != filepath.Clean(home.Dir()) {
			return refused(rid, "permission_denied", "")
		}
		surface := strOrEmpty(p["surface"])
		if surface == "" {
			surface = "core"
		}
		if messages && !locales.ValidSurface(surface) {
			return Err(rid, 4002, "surface must be one of core, tui, desktop")
		}
		catalog := locales.New(root)
		if !messages {
			return OK(rid, map[string]any{"languages": catalog.Languages()})
		}
		lang := catalog.Resolve(strOrEmpty(p["lang"]))
		return OK(rid, map[string]any{"lang": lang, "surface": surface, "messages": catalog.Messages(lang, surface)})
	}
}
