package plugins

import (
	"fmt"
	"strings"
)

// PipEntryPoint is a fixture hermes_agent.plugins entry point (no importlib).
type PipEntryPoint struct {
	Name     string
	DistName string // empty → no owning distribution metadata
}

// InstalledVersionFunc is dist name → version (tests inject; may error as not found).
type InstalledVersionFunc func(dist string) (string, error)

// PyPILatestFunc is dist name → latest version (nil/empty → unknown / not on PyPI).
type PyPILatestFunc func(dist string) (latest string, ok bool)

// ErrPipDistNotFound mirrors PackageNotFoundError for check_pip_plugins.
var ErrPipDistNotFound = fmt.Errorf("distribution not found")

// CheckPipPlugins is official check_pip_plugins with injectable seams.
// Never queries real entry points or PyPI unless the caller injects that.
func CheckPipPlugins(eps []PipEntryPoint, installed InstalledVersionFunc, pypi PyPILatestFunc) []CheckResult {
	var results []CheckResult
	for _, ep := range eps {
		distName := strings.TrimSpace(ep.DistName)
		if distName == "" {
			results = append(results, CheckResult{
				Name:  ep.Name,
				Klass: "pip",
				Reason: "entry point has no owning distribution metadata; " +
					"cannot determine what to check",
			})
			continue
		}
		current, err := installed(distName)
		if err != nil {
			results = append(results, CheckResult{
				Name:   ep.Name,
				Klass:  "pip",
				Reason: fmt.Sprintf("distribution %s not importable", pyQuote(distName)),
			})
			continue
		}
		latest, ok := pypi(distName)
		if !ok {
			results = append(results, CheckResult{
				Name:            ep.Name,
				Klass:           "pip",
				Current:         current,
				UpdateAvailable: nil,
				Reason:          "unknown (not on PyPI)",
			})
			continue
		}
		newer, known := VersionIsNewer(latest, current)
		r := CheckResult{
			Name:    ep.Name,
			Klass:   "pip",
			Current: current,
			Latest:  latest,
		}
		if !known {
			r.UpdateAvailable = nil
			r.Reason = fmt.Sprintf("cannot compare PyPI version %s with installed %s",
				pyQuote(latest), pyQuote(current))
		} else {
			r.UpdateAvailable = &newer
		}
		results = append(results, r)
	}
	return results
}
