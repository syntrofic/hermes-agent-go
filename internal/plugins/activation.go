package plugins

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayctl"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// ReloadRunningGateway is official plugins_activation.reload_running_gateway: ask the gateway
// serving this profile (its own socket, else the root multiplexer's for a served secondary) to
// force plugin re-discovery. nil when no gateway answered.
func ReloadRunningGateway(hermesHome string) map[string]any {
	ans := gatewayctl.Query(hermesHome, "reload-plugins", map[string]any{"home": hermesHome}, 30*time.Second)
	if ans == nil {
		root := home.DefaultRoot()
		if !samePath(root, hermesHome) {
			ans = gatewayctl.Query(root, "reload-plugins", map[string]any{"home": hermesHome}, 30*time.Second)
		}
	}
	return ans
}

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil {
		ra = filepath.Clean(a)
	}
	if err2 != nil {
		rb = filepath.Clean(b)
	}
	return ra == rb
}

// gatewayPresent is official _gateway_present: a gateway pid is live for this profile or the
// root, or a gateway service unit is installed.
func gatewayPresent(hermesHome string) bool {
	for _, h := range []string{hermesHome, home.DefaultRoot()} {
		if gateway.ProbeHome(h).Running {
			return true
		}
	}
	return gateway.ProbeService().Installed
}

func findActivation(summaries any, name string) map[string]any {
	list, _ := summaries.([]any)
	for _, s := range list {
		e, ok := s.(map[string]any)
		if !ok {
			continue
		}
		key := fmt.Sprint(orEmpty(e["key"]))
		leaf := key
		if i := strings.LastIndex(key, "/"); i >= 0 {
			leaf = key[i+1:]
		}
		if n, _ := e["name"].(string); n == name || key == name || leaf == name {
			return e
		}
	}
	return nil
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

// ActivatePluginNow is official activate_plugin_now(name, in_process=False) as hermes-agent-go
// runs it: no Python plugin code loads in this process and no dashboard / Desktop backend is
// asked to load it (D10), so the result is the running gateway's reload answer alone.
func ActivatePluginNow(hermesHome, name string) map[string]any {
	answer := ReloadRunningGateway(hermesHome)
	reloaded := false
	if answer != nil {
		reloaded, _ = answer["reloaded"].(bool)
	}
	var activation map[string]any
	if reloaded {
		activation = findActivation(answer["activations"], name)
	}
	missing := asStringSlice((activation)["missing_dependencies"])
	if len(missing) > 0 {
		cp := map[string]any{}
		for k, v := range activation {
			cp[k] = v
		}
		sort.Strings(missing)
		cp["missing_dependencies"] = toAny(missing)
		cp["missing_in"] = []any{"gateway"}
		activation = cp
	}
	result := map[string]any{"gateway_reloaded": reloaded, "restart_required": !reloaded || len(missing) > 0}
	if activation != nil {
		result["activation"] = activation
	}
	return result
}

// ReportActivation is official report_activation: the activation hint after a CLI enable or
// install, "" when there is nothing to say (the caller prints it dimmed).
func ReportActivation(hermesHome, name string) string {
	return ActivationHint(ActivatePluginNow(hermesHome, name), gatewayPresent(hermesHome))
}

func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
