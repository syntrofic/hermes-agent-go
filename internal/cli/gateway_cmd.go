package cli

import (
	"fmt"
	"slices"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

func init() {
	Register("gateway status", cmdGatewayStatus)
	Register("gateway list", cmdGatewayList)
	Register("status", cmdAgentStatus)
}

var gatewayManager = gateway.NewSupervisor
var gatewayPortProbe = gateway.GatewayPortUsed
var gatewayModelsURL = "https://openrouter.ai/api/v1/models"

func cmdGatewayStatus(c *Ctx) int {
	active := gateway.ActiveProfileName()
	if cronServedByMultiplexer(active) {
		fmt.Fprintf(c.Stdout, "✓ Gateway is running (served by the default multiplexer)\n  Check the host from the default profile: hermes gateway status\n")
		return 0
	}
	manager := gatewayManager(boolArg(c, "system"))
	if info := manager.Inspect(); info.Installed {
		manager.Status(c.Stdout, info, boolArg(c, "deep"), boolArg(c, "full"))
		return 0
	}
	fmt.Fprint(c.Stdout, gateway.FormatGatewayStatus(gateway.ProbeHome(home.Dir()), gateway.HostKind(), gateway.ListProfiles()))
	return 0
}

func cmdGatewayList(c *Ctx) int {
	profiles := gateway.ListProfiles()
	for i, p := range profiles {
		if p.GatewayRunning {
			continue
		}
		if cronServedByMultiplexer(p.Name) {
			profiles[i].GatewayRunning = true
			continue
		}
		manager := gatewayManager(false)
		manager.ProfileHome = p.Path
		if info := manager.Inspect(); info.Running {
			profiles[i].GatewayRunning = true
			profiles[i].PID = info.PID
		}
	}
	fmt.Fprint(c.Stdout, gateway.FormatGatewayList(profiles, gateway.ActiveProfileName()))
	return 0
}

func statusAuthInventory() (map[string]bool, []string) {
	connected := map[string]bool{}
	store := oauth.DefaultStore()
	doc, err := store.Load()
	if err != nil {
		return connected, nil
	}
	pool, err := store.ReadCredentialPool()
	if err != nil {
		return connected, nil
	}
	dot := dotenv.ParseFile(home.EnvPath())
	for _, name := range authCatalog.Listed {
		rows, _ := authRows(pool, name)
		spec := authCatalog.Providers[name]
		if spec.Kind == "api_key" {
			for _, key := range spec.Env {
				if !authSourceSuppressed(doc, name, "env:"+key) && authUsable(name, authVariable(dot, key)) {
					connected[name] = true
					break
				}
			}
		} else if state, _ := store.ProviderStateWithSource(doc, name); state != nil {
			connected[name] = authString(state, "refresh_token") != "" || authString(state, "access_token") != "" || authString(state, "agent_key") != ""
			if !connected[name] {
				token, _ := fallbackStoredKey(name)
				connected[name] = token != ""
			}
		}
		for _, row := range rows {
			if authString(row, "last_status") != oauth.StatusDead && authString(row, "access_token") != "" {
				connected[name] = true
				break
			}
		}
	}
	var labels []string
	for name, ok := range connected {
		if ok && authCatalog.Providers[name].Name != "" {
			labels = append(labels, authCatalog.Providers[name].Name)
		}
	}
	slices.Sort(labels)
	return connected, slices.Compact(labels)
}

func cmdAgentStatus(c *Ctx) int {
	auth, names := statusAuthInventory()
	info := gatewayManager(false).Inspect()
	served := cronServedByMultiplexer(gateway.ActiveProfileName())
	if boolArg(c, "full") || boolArg(c, "deep") {
		s := gateway.CollectFullStatus()
		s.Authenticated = auth
		if info.Installed {
			s.Manager = info.Manager
			s.ServiceInstalled = true
			s.ServiceRunning = info.Running
			if info.PID > 0 && !slices.Contains(s.Gateway.PIDs, info.PID) {
				s.Gateway.PIDs = append(s.Gateway.PIDs, info.PID)
			}
		}
		if served {
			s.Gateway.Running = true
			s.Manager = "default multiplexer"
		}
		if boolArg(c, "deep") {
			s.DeepChecks = gateway.DeepChecks(gatewayModelsURL, gatewayPortProbe)
		}
		fmt.Fprint(c.Stdout, gateway.FormatFullStatus(s))
		return 0
	}
	snap := gateway.ProbeHome(home.Dir())
	running := snap.Running || info.Running || served
	text := "stopped"
	if running {
		text = "running"
	}
	if served {
		text = "served by the default multiplexer"
	}
	fmt.Fprint(c.Stdout, gateway.FormatAgentStatus(gateway.ConfiguredModelLabel(), gateway.ConfiguredProviderLabel(), names, gateway.ConnectedLabels(), running, text, gateway.CronJobSummary(home.Dir())))
	return 0
}
