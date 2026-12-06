package plugins

import (
	"fmt"
	"io"
)

// CapabilityConsentOptions drive RunCapabilityConsent (official _run_capability_consent).
type CapabilityConsentOptions struct {
	Interactive bool
	// AskYes answers the grant prompt; nil counts as decline.
	AskYes func(prompt string) bool
}

// RunCapabilityConsent is official _run_capability_consent write path: show pending
// capabilities, fail closed without TTY, record grants on accept. Returns whether
// granted (true also when nothing pending). log receives plain progress lines.
func RunCapabilityConsent(home, pluginID string, declared []string, context string, opts CapabilityConsentOptions, log io.Writer) (bool, error) {
	if log == nil {
		log = io.Discard
	}
	entry := PluginEntryConfig(home, pluginID)
	pending := PendingCapabilities(entry, declared)
	if len(pending) == 0 {
		if len(declared) > 0 {
			if err := RecordConsent(home, pluginID, nil, declared); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	fmt.Fprintln(log, CapabilityConsentHeader(pluginID, context))
	for _, cap := range pending {
		fmt.Fprintln(log, CapabilityConsentBullet(cap))
	}
	fmt.Fprintln(log, CapabilityConsentTrustNote())
	if !opts.Interactive {
		fmt.Fprintln(log, CapabilityConsentNonInteractiveRefuse(pluginID))
		return false, nil
	}
	ask := opts.AskYes
	accepted := ask != nil && ask(CapabilityConsentGrantPrompt())
	if accepted {
		if err := RecordConsent(home, pluginID, pending, declared); err != nil {
			return false, err
		}
		fmt.Fprintln(log, CapabilityConsentGrantedLine(pluginID, pending))
		return true, nil
	}
	fmt.Fprintln(log, CapabilityConsentDeclinedLine(pluginID))
	return false, nil
}
