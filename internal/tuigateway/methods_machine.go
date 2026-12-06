package tuigateway

import "github.com/syntrofic/hermes-agent-go/internal/hostfacts"

// Official methods_machine.py machine.facts: host summary for desktop first-run
// onboarding. Unscoped (hardware + OS account belong to the host). full_name is
// stripped here — only the onboarding name card receives it.

func init() {
	Register("machine.facts", func(c Conn, rid any, params map[string]any) any {
		s := hostfacts.Read()
		out := map[string]any{
			"machine":         s.Machine,
			"machine_kind":    s.MachineKind,
			"has_nvidia_gpu":  s.HasNvidiaGPU,
			"nvidia_platform": s.NvidiaPlatform,
			"locale":          s.Locale,
		}
		return OK(rid, out)
	})
}
