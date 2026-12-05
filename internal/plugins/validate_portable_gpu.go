package plugins

import (
	"fmt"
	"sort"
	"strings"
)

// Official GPU_LABELS — only nvidia; availability never probes real GPUs here.
var gpuLabels = map[string]string{
	"nvidia": "an NVIDIA GPU",
}

// testHostGPUClass, when set (tests only), overrides hostGPUClass. Production is always "unknown"
// (official: unreadable GPU passes; we do not read sysfs/registry/WMI).
var testHostGPUClass func() string

func hostGPUClass() string {
	if testHostGPUClass != nil {
		return testHostGPUClass()
	}
	return "unknown"
}

func gpuLabel(gpu string) string {
	if s, ok := gpuLabels[gpu]; ok {
		return s
	}
	return "a supported GPU"
}

func sortedGPULabelKeys() []string {
	out := make([]string, 0, len(gpuLabels))
	for k := range gpuLabels {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// pythonListQuote formats keys like official sorted(GPU_LABELS) → ['nvidia'].
func pythonListQuote(keys []string) string {
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = "'" + k + "'"
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func requiredGPU(raw map[string]any) (string, bool) {
	req, _ := raw["requires"].(map[string]any)
	if req == nil {
		return "", false
	}
	g, ok := req["gpu"]
	if !ok || g == nil {
		return "", false
	}
	s, ok := g.(string)
	if !ok || s == "" {
		return "", false
	}
	return s, true
}

// validateRequires is official parse_requires (declaration typography only).
func validateRequires(where string, req map[string]any, app map[string]any) error {
	if req == nil {
		return nil
	}
	allowed := map[string]bool{"app": true, "min_version": true, "gpu": true}
	var unknown []string
	for k := range req {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return fmt.Errorf("%s: requires has unknown keys %s", where, pythonListQuote(unknown))
	}
	if g, has := req["gpu"]; has && g != nil {
		gs, ok := g.(string)
		if !ok || gpuLabels[gs] == "" {
			return fmt.Errorf("%s: requires.gpu must be one of %s", where, pythonListQuote(sortedGPULabelKeys()))
		}
	}
	needsApp := false
	if a, has := req["app"]; has {
		b, ok := a.(bool)
		if !ok {
			return fmt.Errorf("%s: requires.app must be a boolean", where)
		}
		needsApp = b
	}
	if needsApp && app == nil {
		return fmt.Errorf("%s: requires.app is true but the declaration has no 'app' block", where)
	}
	if minRaw, has := req["min_version"]; has {
		minVer, ok := minRaw.(string)
		if !ok || !dottedVersionRE.MatchString(minVer) {
			return fmt.Errorf("%s: requires.min_version must be a dotted numeric string", where)
		}
		if !needsApp {
			return fmt.Errorf("%s: requires.min_version needs requires.app: true", where)
		}
		// unversioned check remains in validatePortableServerDeclaration after app blocks validated
	}
	return nil
}
