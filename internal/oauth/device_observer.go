package oauth

import "github.com/syntrofic/hermes-agent-go/internal/pyval"

// DeviceObserver lets an asynchronous host show the public device prompt
// and serialize a successful save against cancellation. The provider's
// private device code and verifier never leave the flow.
type DeviceObserver struct {
	Prompt func(link, userCode string, expiresIn, pollInterval int)
	Save   func(provider string, state *pyval.Map) error
}

func (o DeviceObserver) prompt(link, code string, ttl, interval int) {
	if o.Prompt != nil {
		o.Prompt(link, code, ttl, interval)
	}
}

func (o DeviceObserver) save(store *Store, provider string, state *pyval.Map) error {
	if o.Save != nil {
		return o.Save(provider, state)
	}
	return store.SaveActiveProviderState(provider, state)
}
