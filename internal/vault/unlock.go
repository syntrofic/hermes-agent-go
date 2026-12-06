package vault

import "sync"

// Process-memory unlock tokens (official unlock.py subset for lock/status).

var (
	unlockMu sync.Mutex
	unlocked = map[string]struct{}{} // backend name → unlocked
)

// Lock forgets one backend (or all when name=="").
func Lock(name string) {
	unlockMu.Lock()
	defer unlockMu.Unlock()
	if name == "" {
		unlocked = map[string]struct{}{}
		return
	}
	delete(unlocked, name)
}

// MarkUnlocked records a successful unlock (for later PRs that call manager CLIs).
func MarkUnlocked(name string) {
	unlockMu.Lock()
	defer unlockMu.Unlock()
	unlocked[name] = struct{}{}
}

// IsUnlocked is the status probe (does not extend TTL).
func IsUnlocked(name string) bool {
	unlockMu.Lock()
	defer unlockMu.Unlock()
	_, ok := unlocked[name]
	return ok
}
