// Package delegation owns the profile-scoped spawn limits and pause switch
// shared by gateway RPCs and the live delegate_task tool.
package delegation

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	DefaultMaxDepth    = 1
	DefaultMaxChildren = 10
)

var (
	ErrPaused      = errors.New("delegation is paused")
	ErrDepth       = errors.New("delegation depth limit reached")
	ErrConcurrency = errors.New("delegation concurrency limit reached")
)

type Limits struct {
	MaxSpawnDepth         int
	MaxConcurrentChildren int
}

// Config reads only the selected profile. Substitution templates stay inert,
// so one profile can never borrow secrets or limits from the process env.
func Config(home string) Limits {
	out := Limits{MaxSpawnDepth: DefaultMaxDepth, MaxConcurrentChildren: DefaultMaxChildren}
	cfg, err := config.LoadForProfileEdit(filepath.Join(home, "config.yaml"))
	if err != nil {
		return out
	}
	section, _ := config.GetNested(cfg, []string{"delegation"})
	values, _ := section.(*pyval.Map)
	if values == nil {
		return out
	}
	if n, ok := integer(values.M["max_spawn_depth"]); ok {
		out.MaxSpawnDepth = max(1, n)
	}
	if n, ok := integer(values.M["max_concurrent_children"]); ok {
		out.MaxConcurrentChildren = max(1, n)
	}
	return out
}

func integer(raw any) (int, bool) {
	switch n := raw.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		if n < math.MinInt || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case uint:
		if uint64(n) > uint64(math.MaxInt) {
			return 0, false
		}
		return int(n), true
	case uint64:
		if n > uint64(math.MaxInt) {
			return 0, false
		}
		return int(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || n != math.Trunc(n) || n < math.MinInt || n > math.MaxInt {
			return 0, false
		}
		return int(n), true
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(n))
		return parsed, err == nil
	default:
		return 0, false
	}
}

var state = struct {
	sync.Mutex
	paused map[string]bool
	active map[string]int
}{paused: map[string]bool{}, active: map[string]int{}}

func key(home string) string {
	if absolute, err := filepath.Abs(home); err == nil {
		home = absolute
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	return filepath.Clean(home)
}

func IsPaused(home string) bool {
	state.Lock()
	defer state.Unlock()
	return state.paused[key(home)]
}

func SetPaused(home string, paused bool) bool {
	state.Lock()
	defer state.Unlock()
	k := key(home)
	if paused {
		state.paused[k] = true
	} else {
		delete(state.paused, k)
	}
	return paused
}

// Gate validates one proposed spawn against the current profile state. active
// is the number of children running before this proposal.
func Gate(home string, depth, active int) error {
	if IsPaused(home) {
		return ErrPaused
	}
	limits := Config(home)
	if depth >= limits.MaxSpawnDepth {
		return fmt.Errorf("%w (depth=%d, max_spawn_depth=%d)", ErrDepth, depth, limits.MaxSpawnDepth)
	}
	if active >= limits.MaxConcurrentChildren {
		return fmt.Errorf("%w (max_concurrent_children=%d)", ErrConcurrency, limits.MaxConcurrentChildren)
	}
	return nil
}

// Acquire atomically reserves count child slots for the whole lifetime of a
// delegate_task call. The returned release function is idempotent.
func Acquire(home string, depth, count int) (func(), error) {
	if count < 1 {
		return nil, ErrConcurrency
	}
	k := key(home)
	state.Lock()
	defer state.Unlock()
	if state.paused[k] {
		return nil, ErrPaused
	}
	limits := Config(home)
	if depth >= limits.MaxSpawnDepth {
		return nil, fmt.Errorf("%w (depth=%d, max_spawn_depth=%d)", ErrDepth, depth, limits.MaxSpawnDepth)
	}
	if count > limits.MaxConcurrentChildren || state.active[k]+count > limits.MaxConcurrentChildren {
		return nil, fmt.Errorf("%w (requested=%d, active=%d, max_concurrent_children=%d)", ErrConcurrency, count, state.active[k], limits.MaxConcurrentChildren)
	}
	state.active[k] += count
	var once sync.Once
	return func() {
		once.Do(func() {
			state.Lock()
			state.active[k] = max(0, state.active[k]-count)
			state.Unlock()
		})
	}, nil
}

// Active is used by delegation.status and tests without exposing mutable state.
func Active(home string) int {
	state.Lock()
	defer state.Unlock()
	return state.active[key(home)]
}
