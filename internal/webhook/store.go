// Package webhook is the CLI side of official hermes_cli/webhook.py (v0.23.6): the dynamic
// subscription store ($HERMES_HOME/webhook_subscriptions.json), route URLs, delivery-target checks
// and the signed test POST.
package webhook

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyjsonfile"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	SubscriptionsFilename = "webhook_subscriptions.json"
	lockFilename          = ".webhook_subscriptions.lock"
)

// SubscriptionsPath is _subscriptions_path.
func SubscriptionsPath() string { return filepath.Join(home.Dir(), SubscriptionsFilename) }

// Load is _load_subscriptions: one whole snapshot; unreadable or malformed reads as {}.
func Load() *pyval.Map { return pyjsonfile.Load(SubscriptionsPath()) }

func save(subs *pyval.Map) error { return pyjsonfile.SaveAtomic(SubscriptionsPath(), subs, 0o600) }

// Mutate is _mutate_subscriptions: lock, re-read, mutate, atomically publish (only when mutate
// returns nil).
func Mutate(mutate func(subs *pyval.Map) error) error {
	return pyjsonfile.WithFlock(filepath.Join(home.Dir(), lockFilename), 0, func() error {
		subs := Load()
		if err := mutate(subs); err != nil {
			return err
		}
		return save(subs)
	})
}

// ErrConflict is SubscriptionMutationConflict.
type ErrConflict struct{ Name string }

func (e ErrConflict) Error() string {
	return fmt.Sprintf("Webhook subscription '%s' changed concurrently; retry the operation.", e.Name)
}

// Replace is _replace_subscription: CAS one route against the snapshot `expected` (nil = missing);
// an explicit enabled:false on the replaced record survives. Returns the published route.
func Replace(name string, route *pyval.Map, expected any, expectedMissing bool) (*pyval.Map, error) {
	var published *pyval.Map
	err := Mutate(func(subs *pyval.Map) error {
		current, present := subs.M[name]
		if present == expectedMissing || (!expectedMissing && !pyjsonfile.PyEqual(current, expected)) {
			return ErrConflict{name}
		}
		published = route
		if cm, ok := current.(*pyval.Map); ok {
			if b, ok := cm.M["enabled"].(bool); ok && !b {
				published = copyMap(route)
				published.Set("enabled", false)
			}
		}
		subs.Set(name, published)
		return nil
	})
	return published, err
}

// ErrNotFound is the KeyError _cmd_remove catches.
var ErrNotFound = errors.New("no such subscription")

// Remove deletes one route.
func Remove(name string) error {
	return Mutate(func(subs *pyval.Map) error {
		if _, ok := subs.M[name]; !ok {
			return ErrNotFound
		}
		subs.Delete(name)
		return nil
	})
}

func copyMap(m *pyval.Map) *pyval.Map {
	out := pyval.NewMap()
	for _, k := range m.Keys {
		out.Set(k, m.M[k])
	}
	return out
}

// CreatedAt is time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()).
func CreatedAt() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }
