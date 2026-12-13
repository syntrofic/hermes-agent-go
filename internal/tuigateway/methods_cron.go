package tuigateway

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

func init() { Register("cron.manage", cronManage) }

// cronManage binds the profile through the tool environment, without changing
// HERMES_HOME for other RPCs handled by this process.
func cronManage(c Conn, id any, p map[string]any) any {
	if c.OwnerCapabilities != nil && !c.OwnerCapabilities["cron:manage"] {
		return refused(id, "permission_denied", "")
	}
	if bad := RejectExtra(id, "cron.manage", p, "profile", "action", "name", "schedule", "prompt", "deliver", "repeat", "include_disabled", "continuity"); bad != nil {
		return bad
	}
	profile := StrParam(p, "profile", "")
	dir, ok := projectHome(profile)
	if c.Authority != nil {
		if profile != "" && profile != "default" && profile != c.Authority.Profile {
			return refused(id, "profile_mismatch", "profile")
		}
		dir, ok = c.Authority.Profile, true
	}
	if !ok {
		return Err(id, 4064, fmt.Sprintf("profile '%s' not found", profile))
	}
	action := StrParam(p, "action", "list")
	name := StrParam(p, "name", "")
	args := map[string]any{"action": action}
	switch action {
	case "list":
		args["include_disabled"] = TruthyDefault(p["include_disabled"], false)
	case "add":
		args = map[string]any{"action": "create", "name": name, "schedule": StrParam(p, "schedule", ""), "prompt": StrParam(p, "prompt", ""), "deliver": StrParam(p, "deliver", "")}
		if raw := strings.TrimSpace(fmt.Sprint(p["repeat"])); raw != "" && strings.Trim(raw, "0123456789") == "" {
			n, err := strconv.Atoi(raw)
			if err != nil {
				return Err(id, 5023, err.Error())
			}
			args["repeat"] = n
		}
		if p["continuity"] != nil {
			args["continuity"] = TruthyDefault(p["continuity"], false)
		}
	case "remove", "pause", "resume":
		args["job_id"] = name
	default:
		return Err(id, 4016, "unknown cron action: "+action)
	}
	raw := tools.CronjobManage(args, tools.Env{HermesHome: dir})
	var result map[string]any
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		return Err(id, 5023, err.Error())
	}
	if action == "list" && profile != "" {
		result["scoped"] = profile
	}
	return OK(id, result)
}
