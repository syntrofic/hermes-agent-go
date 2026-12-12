package gatewayattach

import (
	"errors"
	"os"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// EditSession routes writes to the known owner or reserves an absent profile
// offline. Incompatible, unreachable and draining owners never fall back.
func EditSession(dir string, m store.GatewayMutation, forward func(string, []string) (map[string]any, error)) (map[string]any, error) {
	profile, err := gatewayProfileHome(dir)
	if err != nil {
		return nil, err
	}
	result, err := Attach(profile, false, false, 3*time.Second)
	if err != nil {
		return nil, err
	}
	if result.Receipt.State == StateReady && result.Receipt.Endpoint != nil && result.Ticket != "" {
		url, protocols := WSTarget(*result.Receipt.Endpoint, result.Ticket)
		return forward(url, protocols)
	}
	if result.Receipt.State != StateAbsent {
		return nil, errors.New("session owner unavailable")
	}
	if !store.InitializedSessionStore(store.DefaultPath(profile)) && m.Operation != "import" {
		return nil, os.ErrNotExist
	}
	lock, err := reserveControl(profile)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.MutateReservedSession(lock, m)
}
