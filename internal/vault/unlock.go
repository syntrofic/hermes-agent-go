package vault

import (
	"path/filepath"
	"sync"
	"time"
)

const defaultUnlockIdleTTL = 30 * time.Minute

type unlockKey struct {
	profile string
	backend string
}

type unlockToken struct {
	value    []byte
	lastUsed time.Time
}

// UnlockGeneration fences an in-flight manager unlock against profile locks,
// all-manager locks and process shutdown.
type UnlockGeneration struct {
	backend uint64
	profile uint64
	process uint64
}

// unlockState keeps tokens, owners and lock generations in separate maps. An
// expired token releases its bytes while its generation and owner remain, so a
// late unlock still cannot undo a lock or a session teardown.
var unlockState = struct {
	sync.Mutex
	tokens             map[unlockKey]unlockToken
	owners             map[unlockKey]string
	generations        map[unlockKey]uint64
	profileGenerations map[string]uint64
	processGeneration  uint64
	timer              *time.Timer
	idleTTL            time.Duration
}{
	tokens:             map[unlockKey]unlockToken{},
	owners:             map[unlockKey]string{},
	generations:        map[unlockKey]uint64{},
	profileGenerations: map[string]uint64{},
	idleTTL:            defaultUnlockIdleTTL,
}

func profileUnlockKey(profile, backend string) unlockKey {
	if profile == "" {
		profile = filepath.Dir(Dir())
	}
	if abs, err := filepath.Abs(profile); err == nil {
		profile = abs
	}
	return unlockKey{profile: filepath.Clean(profile), backend: backend}
}

// armLocked schedules the earliest expiry. The caller holds unlockState.
func armUnlockedLocked() {
	if unlockState.timer != nil {
		unlockState.timer.Stop()
		unlockState.timer = nil
	}
	if len(unlockState.tokens) == 0 {
		return
	}
	var earliest time.Time
	for _, token := range unlockState.tokens {
		expires := token.lastUsed.Add(unlockState.idleTTL)
		if earliest.IsZero() || expires.Before(earliest) {
			earliest = expires
		}
	}
	delay := time.Until(earliest)
	if delay < 0 {
		delay = 0
	}
	unlockState.timer = time.AfterFunc(delay+time.Millisecond, expireUnlockTokens)
}

func expireUnlockTokens() {
	unlockState.Lock()
	defer unlockState.Unlock()
	unlockState.timer = nil
	now := time.Now()
	for key, token := range unlockState.tokens {
		if now.Sub(token.lastUsed) > unlockState.idleTTL {
			clear(token.value)
			delete(unlockState.tokens, key)
		}
	}
	armUnlockedLocked()
}

func forgetUnlockLocked(key unlockKey) {
	if token, ok := unlockState.tokens[key]; ok {
		clear(token.value)
	}
	delete(unlockState.tokens, key)
	delete(unlockState.owners, key)
	unlockState.generations[key]++
}

// Lock forgets one backend in the active profile, or all when name is empty.
func Lock(name string) { LockProfile("", name) }

// LockProfile is official lock(profile_key=...). A lock also fences an unlock
// that started before it and has not returned yet.
func LockProfile(profile, name string) {
	unlockState.Lock()
	defer unlockState.Unlock()
	if name != "" {
		forgetUnlockLocked(profileUnlockKey(profile, name))
	} else {
		home := profileUnlockKey(profile, "").profile
		unlockState.profileGenerations[home]++
		for key := range unlockState.generations {
			if key.profile == home {
				forgetUnlockLocked(key)
			}
		}
		for key := range unlockState.tokens {
			if key.profile == home {
				forgetUnlockLocked(key)
			}
		}
	}
	armUnlockedLocked()
}

// MarkUnlocked records successful interactive state for the active profile.
func MarkUnlocked(name string) {
	StoreSessionToken("", name, "interactive", "", BeginUnlock("", name))
}

// BeginUnlock snapshots a profile/backend lock generation before spawning a CLI.
func BeginUnlock(profile, backend string) UnlockGeneration {
	unlockState.Lock()
	defer unlockState.Unlock()
	key := profileUnlockKey(profile, backend)
	home := profileUnlockKey(profile, "").profile
	return UnlockGeneration{
		backend: unlockState.generations[key],
		profile: unlockState.profileGenerations[home],
		process: unlockState.processGeneration,
	}
}

// StoreSessionToken commits a manager token only when no lock raced the child.
// The owner is the gateway session that asked for the unlock.
func StoreSessionToken(profile, backend, token, owner string, generation UnlockGeneration) bool {
	unlockState.Lock()
	defer unlockState.Unlock()
	key := profileUnlockKey(profile, backend)
	home := profileUnlockKey(profile, "").profile
	if token == "" || unlockState.generations[key] != generation.backend ||
		unlockState.profileGenerations[home] != generation.profile ||
		unlockState.processGeneration != generation.process {
		return false
	}
	if previous, ok := unlockState.tokens[key]; ok {
		clear(previous.value)
	}
	unlockState.tokens[key] = unlockToken{value: []byte(token), lastUsed: time.Now()}
	unlockState.owners[key] = owner
	armUnlockedLocked()
	return true
}

// SessionToken returns one live token and refreshes its idle deadline.
func SessionToken(profile, backend string) string {
	unlockState.Lock()
	defer unlockState.Unlock()
	key := profileUnlockKey(profile, backend)
	token, ok := unlockState.tokens[key]
	if !ok {
		return ""
	}
	if time.Since(token.lastUsed) > unlockState.idleTTL {
		clear(token.value)
		delete(unlockState.tokens, key)
		armUnlockedLocked()
		return ""
	}
	token.lastUsed = time.Now()
	unlockState.tokens[key] = token
	armUnlockedLocked()
	return string(token.value)
}

// IsProfileUnlocked is a status probe and does not extend the idle deadline.
func IsProfileUnlocked(profile, backend string) bool {
	unlockState.Lock()
	defer unlockState.Unlock()
	token, ok := unlockState.tokens[profileUnlockKey(profile, backend)]
	return ok && time.Since(token.lastUsed) <= unlockState.idleTTL
}

// IsUnlocked checks the active profile.
func IsUnlocked(name string) bool { return IsProfileUnlocked("", name) }

// ReleaseProfileSession forgets only tokens owned by one gateway session.
func ReleaseProfileSession(profile, sessionID string) {
	if sessionID == "" {
		return
	}
	unlockState.Lock()
	defer unlockState.Unlock()
	home := profileUnlockKey(profile, "").profile
	for key, owner := range unlockState.owners {
		if key.profile == home && owner == sessionID {
			forgetUnlockLocked(key)
		}
	}
	armUnlockedLocked()
}

// LockEveryProfile clears process-memory tokens during shutdown.
func LockEveryProfile() {
	unlockState.Lock()
	defer unlockState.Unlock()
	unlockState.processGeneration++
	for key := range unlockState.tokens {
		forgetUnlockLocked(key)
	}
	armUnlockedLocked()
}

// SetUnlockIdleTTLForTest is used by package tests to exercise timer expiry.
func SetUnlockIdleTTLForTest(ttl time.Duration) func() {
	unlockState.Lock()
	previous := unlockState.idleTTL
	unlockState.idleTTL = ttl
	if len(unlockState.tokens) == 0 {
		unlockState.generations = map[unlockKey]uint64{}
		unlockState.owners = map[unlockKey]string{}
		unlockState.profileGenerations = map[string]uint64{}
	}
	armUnlockedLocked()
	unlockState.Unlock()
	return func() { SetUnlockIdleTTLForTest(previous) }
}

// ResetForTest drops profile unlock state without changing lock semantics.
func ResetForTest() {
	unlockState.Lock()
	unlockState.tokens = map[unlockKey]unlockToken{}
	unlockState.owners = map[unlockKey]string{}
	unlockState.generations = map[unlockKey]uint64{}
	unlockState.profileGenerations = map[string]uint64{}
	armUnlockedLocked()
	unlockState.Unlock()
}
