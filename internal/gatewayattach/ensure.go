package gatewayattach

import (
	"sync"
	"time"
)

var (
	ownersMu   sync.Mutex
	liveOwners = map[string]*Owner{}
)

// EnsureRuntime is official ensure_gateway_runtime for the attach path.
// It discovers and, when needed, starts a local control-plane owner (StartOwner)
// with loopback api_origin until full `hermes gateway run` lands.
func EnsureRuntime(profileHome string, timeout time.Duration, idleExit bool) Discovery {
	_ = idleExit
	if timeout <= 0 {
		timeout = DefaultEnsureTimeout
	}
	deadline := time.Now().Add(timeout)
	home, err := gatewayProfileHome(profileHome)
	if err != nil {
		home = profileHome
	}
	delay := 25 * time.Millisecond
	requested := false
	for {
		remaining := time.Until(deadline)
		if remaining < 0 {
			remaining = 0
		}
		discTimeout := remaining
		if discTimeout > DiscoverTimeout {
			discTimeout = DiscoverTimeout
		}
		if discTimeout <= 0 {
			discTimeout = time.Millisecond
		}
		obs, err := DiscoverEndpoint(home, discTimeout)
		if err != nil {
			return Discovery{State: StateInaccessible, ReasonCode: "invalid_invocation", Detail: err.Error()}
		}
		if Attachable(obs) {
			return obs
		}
		if time.Now().After(deadline) {
			return obs
		}
		if !requested && obs.State == StateAbsent {
			api := "http://127.0.0.1:18765"
			tickets := NewTicketStore("owner", []string{home})
			o, serr := StartOwner(OwnerConfig{
				Home:       home,
				ProfileID:  home,
				InstanceID: "owner",
				APIOrigin:  api,
				Tickets:    tickets,
			})
			if serr == nil {
				requested = true
				ownersMu.Lock()
				liveOwners[home] = o
				ownersMu.Unlock()
			}
		}
		sleep := delay
		if rem := time.Until(deadline); sleep > rem {
			sleep = rem
		}
		if sleep > 0 {
			time.Sleep(sleep)
		}
		if delay < 50*time.Millisecond {
			next := time.Duration(float64(delay) * 1.5)
			if next > 50*time.Millisecond {
				next = 50 * time.Millisecond
			}
			delay = next
		}
		if time.Now().After(deadline) {
			obs, _ = DiscoverEndpoint(home, time.Millisecond)
			return obs
		}
	}
}

// StopLiveOwner stops an ensure-spawned owner for home (tests).
func StopLiveOwner(home string) {
	ownersMu.Lock()
	o := liveOwners[home]
	delete(liveOwners, home)
	ownersMu.Unlock()
	if o != nil {
		o.Stop()
	}
}
