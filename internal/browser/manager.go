package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	homepkg "github.com/syntrofic/hermes-agent-go/internal/home"
)

// Manager owns live browser endpoints and CDP supervisors. Every key includes
// the absolute profile home so one gateway profile cannot reach another's
// browser, harness daemon or supervisor.
type Manager struct {
	mu          sync.Mutex
	live        map[string]string
	generation  map[string]uint64
	supervisors map[string]*Supervisor
}

var DefaultManager = NewManager()

func NewManager() *Manager {
	return &Manager{live: map[string]string{}, generation: map[string]uint64{}, supervisors: map[string]*Supervisor{}}
}

func ProfileKey(home string) string {
	if strings.TrimSpace(home) == "" {
		home = homepkg.Dir()
	}
	if absolute, err := filepath.Abs(strings.TrimSpace(home)); err == nil {
		home = absolute
	}
	return filepath.Clean(home)
}

// Raw applies live connect, the profile's own .env, then browser.cdp_url. It
// never probes the network and never reads the launch profile's environment.
func (m *Manager) Raw(home string) string {
	if m == nil {
		m = DefaultManager
	}
	key := ProfileKey(home)
	m.mu.Lock()
	live := m.live[key]
	m.mu.Unlock()
	if live != "" {
		return live
	}
	if raw, err := os.ReadFile(filepath.Join(key, ".env")); err == nil {
		if endpoint := strings.TrimSpace(dotenv.Parse(dotenv.DecodeBytes(raw))["BROWSER_CDP_URL"]); endpoint != "" {
			return endpoint
		}
	}
	if cfg, err := config.Load(filepath.Join(key, "config.yaml")); err == nil {
		if value, ok := config.GetNested(cfg, []string{"browser", "cdp_url"}); ok && value != nil {
			if endpoint, ok := value.(string); ok && strings.TrimSpace(endpoint) != "" {
				return strings.TrimSpace(endpoint)
			}
		}
	}
	return ""
}

// Resolve normalizes an HTTP discovery endpoint to its browser WebSocket.
func (m *Manager) Resolve(ctx context.Context, home string) (string, error) {
	raw := m.Raw(home)
	if raw == "" {
		return "", ErrNoEndpoint
	}
	return Resolve(ctx, raw)
}

// SetLive publishes one profile's endpoint and invalidates its supervisors.
func (m *Manager) SetLive(home, endpoint string) {
	if m == nil {
		m = DefaultManager
	}
	key := ProfileKey(home)
	m.mu.Lock()
	if endpoint == "" {
		delete(m.live, key)
	} else {
		m.live[key] = strings.TrimSpace(endpoint)
	}
	m.generation[key]++
	stopped := m.stopHomeLocked(key)
	m.mu.Unlock()
	stopSupervisors(stopped)
}

func (m *Manager) ClearLive(home string) { m.SetLive(home, "") }

func (m *Manager) Generation(home string) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.generation[ProfileKey(home)]
}

// Policy reads one browser setting from the selected profile.
func Policy(home, key string) any {
	cfg, err := config.Load(filepath.Join(ProfileKey(home), "config.yaml"))
	if err != nil {
		return nil
	}
	value, _ := config.GetNested(cfg, []string{"browser", key})
	return value
}

func (m *Manager) supervisorKey(home, task string) string {
	return ProfileKey(home) + "\x00" + task
}

// Supervisor returns the live supervisor for a task, if one is attached.
func (m *Manager) Supervisor(home, task string) *Supervisor {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.supervisors[m.supervisorKey(home, task)]
}

func (m *Manager) EnsureSupervisor(ctx context.Context, home, task, endpoint string) (*Supervisor, error) {
	if m == nil {
		m = DefaultManager
	}
	if task == "" {
		task = "default"
	}
	key := m.supervisorKey(home, task)
	for {
		m.mu.Lock()
		current := m.supervisors[key]
		generation := m.generation[ProfileKey(home)]
		m.mu.Unlock()
		if current != nil && current.Active() {
			if current.Endpoint() == endpoint {
				return current, nil
			}
			resolved, err := Resolve(ctx, endpoint)
			if err == nil && resolved == current.Endpoint() {
				return current, nil
			}
			m.mu.Lock()
			if m.supervisors[key] == current {
				delete(m.supervisors, key)
				m.mu.Unlock()
				current.Stop()
			} else {
				m.mu.Unlock()
			}
			continue
		}
		supervisor, err := StartSupervisor(ctx, task, endpoint, SupervisorOptions{})
		if err != nil {
			return nil, err
		}
		m.mu.Lock()
		if m.generation[ProfileKey(home)] != generation {
			m.mu.Unlock()
			supervisor.Stop()
			continue
		}
		current = m.supervisors[key]
		if current != nil && current.Active() && current.Endpoint() == supervisor.Endpoint() {
			m.mu.Unlock()
			supervisor.Stop()
			return current, nil
		}
		m.supervisors[key] = supervisor
		m.mu.Unlock()
		if current != nil {
			current.Stop()
		}
		return supervisor, nil
	}
}

func (m *Manager) StopTask(home, task string) {
	m.mu.Lock()
	supervisor := m.supervisors[m.supervisorKey(home, task)]
	delete(m.supervisors, m.supervisorKey(home, task))
	m.mu.Unlock()
	if supervisor != nil {
		supervisor.Stop()
	}
}

// StopHome is called on browser disconnect and gateway shutdown.
func (m *Manager) StopHome(home string) {
	key := ProfileKey(home)
	m.mu.Lock()
	stopped := m.stopHomeLocked(key)
	m.mu.Unlock()
	stopSupervisors(stopped)
}

func stopSupervisors(stopped []*Supervisor) {
	for _, supervisor := range stopped {
		supervisor.Stop()
	}
}

// stopHomeLocked removes every task supervisor for one profile. The caller
// holds m.mu and stops the returned supervisors after releasing it.
func (m *Manager) stopHomeLocked(key string) []*Supervisor {
	var stopped []*Supervisor
	for taskKey, supervisor := range m.supervisors {
		if strings.HasPrefix(taskKey, key+"\x00") {
			stopped = append(stopped, supervisor)
			delete(m.supervisors, taskKey)
		}
	}
	return stopped
}
