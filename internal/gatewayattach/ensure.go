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
// The local owner advertises its actual bound port and redeems the same
// single-use tickets that it mints over its private control socket.
func EnsureRuntime(profileHome string, timeout time.Duration, idleExit bool) Discovery {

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
		if Attachable(obs) || (obs.State != StateAbsent && obs.State != StateStarting && obs.State != StateDraining) {
			return obs
		}
		if time.Now().After(deadline) {
			return obs
		}
		if !requested && obs.State == StateAbsent {
			if startProcess != nil {
				if err := startProcess(home, idleExit); err != nil {
					return Discovery{State: StateInaccessible, ReasonCode: "spawn_failed", Detail: err.Error()}
				}
				requested = true
				continue
			}
			o, serr := StartRuntime(home)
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
	if resolved, err := gatewayProfileHome(home); err == nil {
		home = resolved
	}
	ownersMu.Lock()
	o := liveOwners[home]
	delete(liveOwners, home)
	ownersMu.Unlock()
	if o != nil {
		o.Stop()
	}
}
