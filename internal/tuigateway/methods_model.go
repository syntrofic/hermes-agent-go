package tuigateway

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/modelpicker"
)

func init() {
	for _, op := range []string{"model.options", "model.save_key", "model.disconnect"} {
		Register(op, modelRPC(op))
	}
}

func modelRPC(op string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		profile := strings.TrimSpace(strOrEmpty(p["profile"]))
		root, ok := projectHome(profile)
		if !ok {
			return Err(id, 4064, fmt.Sprintf("profile '%s' not found", profile))
		}
		opt := modelpicker.Options{ExplicitOnly: truthy(p["explicit_only"]), IncludeUnconfigured: truthy(p["include_unconfigured"]), Refresh: truthy(p["refresh"])}
		sid := strOrEmpty(p["session_id"])
		if live := findLive(sid); live != nil && sid != "" {
			liveMu.Lock()
			if profile == "" && live.ProfileHome != "" {
				root = live.ProfileHome
			}
			if live.ProfileHome == root {
				opt.Model = live.Model
				opt.Provider = strOrEmpty(live.options["provider"])
				opt.BaseURL = strOrEmpty(live.options["base_url"])
			}
			liveMu.Unlock()
		}
		if c.OwnerCapabilities != nil || !c.LocalOperator && (op != "model.options" || filepath.Clean(root) != filepath.Clean(home.Dir())) {
			return refused(id, "permission_denied", "")
		}
		var result map[string]any
		var failure *modelpicker.Failure
		switch op {
		case "model.options":
			inv, err := modelpicker.Load(root, opt)
			if err != nil {
				return Err(id, 5033, "Failed to list model options")
			}
			if inv.Model == "" {
				if root == home.Dir() {
					inv.Model = startupModel()
				} else {
					inv.Model = preferredSilentDefaultModel
				}
			}
			result = inv.Payload(opt)
		case "model.save_key":
			result, failure = modelpicker.SaveKey(root, strOrEmpty(p["slug"]), strOrEmpty(p["api_key"]), opt)
		case "model.disconnect":
			result, failure = modelpicker.Disconnect(root, strOrEmpty(p["slug"]))
		}
		if failure != nil {
			return Err(id, failure.Code, failure.Message)
		}
		return OK(id, result)
	}
}
