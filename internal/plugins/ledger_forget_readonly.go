package plugins

import (
	"fmt"
	"regexp"
	"strings"
)

// ForgetRegistrations is official PluginLedgerMixin._forget_registrations over
// fixture slices/maps. Removes victims by pointer identity from order and
// ownership ledgers. Does not dispose, write disk, or talk to a manager.
func ForgetRegistrations(
	order []*PluginRegistration,
	ownership map[string][]*PluginRegistration,
	extra map[string][]*PluginRegistration,
	victims []*PluginRegistration,
) (newOrder []*PluginRegistration, newOwnership, newExtra map[string][]*PluginRegistration) {
	if len(victims) == 0 {
		return order, ownership, extra
	}
	ids := map[*PluginRegistration]struct{}{}
	for _, r := range victims {
		if r != nil {
			ids[r] = struct{}{}
		}
	}
	newOrder = filterRegs(order, ids)
	newOwnership = filterLedger(ownership, ids)
	newExtra = filterLedger(extra, ids)
	return newOrder, newOwnership, newExtra
}

func filterRegs(list []*PluginRegistration, ids map[*PluginRegistration]struct{}) []*PluginRegistration {
	if list == nil {
		return nil
	}
	out := make([]*PluginRegistration, 0, len(list))
	for _, r := range list {
		if _, drop := ids[r]; drop {
			continue
		}
		out = append(out, r)
	}
	return out
}

func filterLedger(ledger map[string][]*PluginRegistration, ids map[*PluginRegistration]struct{}) map[string][]*PluginRegistration {
	if ledger == nil {
		return nil
	}
	out := make(map[string][]*PluginRegistration, len(ledger))
	for k, owned := range ledger {
		remaining := filterRegs(owned, ids)
		if len(remaining) == 0 {
			continue
		}
		out[k] = remaining
	}
	return out
}

// RemoveIdentityLast is official _remove_identity: drop the last exact
// pointer match from a slice. Returns whether a removal happened.
func RemoveIdentityLast(values []*PluginRegistration, target *PluginRegistration) ([]*PluginRegistration, bool) {
	if target == nil || len(values) == 0 {
		return values, false
	}
	for i := len(values) - 1; i >= 0; i-- {
		if values[i] == target {
			out := append(append([]*PluginRegistration{}, values[:i]...), values[i+1:]...)
			return out, true
		}
	}
	return values, false
}

// ActivePersistent filters live persistent registrations across an ownership ledger.
func ActivePersistent(ownership map[string][]*PluginRegistration) []*PluginRegistration {
	var out []*PluginRegistration
	for _, owned := range ownership {
		for _, r := range owned {
			if r != nil && r.Persistent && r.Active() {
				out = append(out, r)
			}
		}
	}
	return out
}

// EvictStalePersistent selects parked handles whose (kind,key) is absent from
// current active persistent set. Does not dispose — caller may Dispose stubs.
func EvictStalePersistent(parked, currentActive []*PluginRegistration) []*PluginRegistration {
	current := map[[2]string]struct{}{}
	for _, r := range currentActive {
		if r == nil {
			continue
		}
		current[[2]string{r.Kind, r.Key}] = struct{}{}
	}
	var stale []*PluginRegistration
	for _, r := range parked {
		if r == nil || !r.Active() {
			continue
		}
		if _, ok := current[[2]string{r.Kind, r.Key}]; !ok {
			stale = append(stale, r)
		}
	}
	return stale
}

// EvictPersistentInfoLine is the eviction log typography.
func EvictPersistentInfoLine(kind, key, pluginKey string) string {
	return fmt.Sprintf(
		"Evicting persistent registration %s/%s: plugin '%s' no longer supplies it after re-discovery",
		kind, key, pluginKey)
}

// LoadErrorText is official _load_error_text for fixture exceptions.
// systemExit=true formats SystemExit(code!r); otherwise returns message as-is.
func LoadErrorText(message string, systemExit bool, code any) string {
	if systemExit {
		return fmt.Sprintf("SystemExit(%s) raised during import/register()", auxKeyRepr(code))
	}
	return message
}

var distNameSplit = regexp.MustCompile(`[<>!=~\[;\s]`)

// DistName is official _dist_name: requirement distribution token before operators.
func DistName(req string) string {
	parts := distNameSplit.Split(req, 2)
	if len(parts) == 0 {
		return ""
	}
	return strings.TrimSpace(parts[0])
}
