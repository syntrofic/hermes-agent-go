package tuigateway

import (
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// One poller per live gateway home, shared across transports. Its lifetime
// ends with the last peer. It stores signatures, never catalog contents or
// session prompts. An attached viewer refetches commands on skills.changed.
type gatewayChangeWatcher struct {
	mu          sync.Mutex
	scopes      map[reloadScope]*watchedSkillScope
	peers       map[*transport]Conn
	stop, done  chan struct{}
	desktop     botdesktop.Desktop
	lastLease   botdesktop.Lease
	lastDisplay string
}

type watchedSkillScope struct {
	opts skills.ScanOpts
	sig  [32]byte
}

var gatewayWatchers = struct {
	sync.Mutex
	active map[string]*gatewayChangeWatcher
}{active: map[string]*gatewayChangeWatcher{}}

func watchGatewayChanges(c Conn) func() {
	ambient := skills.DefaultScanOpts()
	key := ambient.HermesHome
	gatewayWatchers.Lock()
	w := gatewayWatchers.active[key]
	if w == nil {
		w = &gatewayChangeWatcher{scopes: map[reloadScope]*watchedSkillScope{}, peers: map[*transport]Conn{}, stop: make(chan struct{}), done: make(chan struct{})}
		w.desktop = botdesktop.New(key)
		w.lastLease = w.desktop.Lease()
		w.lastDisplay = w.desktop.PublishedDisplay()
		w.track(ambient)
		gatewayWatchers.active[key] = w
		go w.run()
	}
	w.mu.Lock()
	w.peers[c.transport] = c
	w.mu.Unlock()
	gatewayWatchers.Unlock()
	return func() {
		gatewayWatchers.Lock()
		w.mu.Lock()
		delete(w.peers, c.transport)
		last := len(w.peers) == 0
		if last {
			delete(gatewayWatchers.active, key)
			close(w.stop)
		}
		w.mu.Unlock()
		gatewayWatchers.Unlock()
		if last {
			<-w.done
		}
	}
}

func publishSkillScope(opts skills.ScanOpts) {
	gatewayWatchers.Lock()
	w := gatewayWatchers.active[home.Dir()]
	gatewayWatchers.Unlock()
	if w != nil {
		w.track(opts)
	}
}

func (w *gatewayChangeWatcher) track(opts skills.ScanOpts) {
	key := reloadScope{opts.HermesHome, opts.Cwd, opts.SessionPlatform}
	w.mu.Lock()
	already := w.scopes[key] != nil || len(w.scopes) >= 33
	w.mu.Unlock()
	if already {
		return
	}
	seed := skills.CatalogSignature(opts)
	w.mu.Lock()
	if w.scopes[key] == nil && len(w.scopes) < 33 {
		w.scopes[key] = &watchedSkillScope{opts, seed}
	}
	w.mu.Unlock()
}

func (w *gatewayChangeWatcher) run() {
	defer close(w.done)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-w.stop:
			return
		case <-tick.C:
			w.poll()
			w.pollDisplay()
		}
	}
}

func (w *gatewayChangeWatcher) poll() {
	w.mu.Lock()
	var scopes []*watchedSkillScope
	for _, scope := range w.scopes {
		scopes = append(scopes, scope)
	}
	w.mu.Unlock()
	changed := false
	for _, scope := range scopes {
		sig := skills.CatalogSignature(scope.opts)
		w.mu.Lock()
		if scope.sig != sig {
			changed = true
			scope.sig = sig
		}
		w.mu.Unlock()
	}
	if changed {
		w.broadcast("skills.changed", map[string]any{})
	}
}

func (w *gatewayChangeWatcher) broadcast(kind string, payload map[string]any) {
	w.mu.Lock()
	var peers []Conn
	for _, c := range w.peers {
		peers = append(peers, c)
	}
	w.mu.Unlock()
	for _, c := range peers {
		_ = c.emit("", kind, payload)
	}
}

func (w *gatewayChangeWatcher) pollDisplay() {
	w.mu.Lock()
	lease := w.desktop.Lease()
	display := w.desktop.PublishedDisplay()
	changed := lease.Epoch != w.lastLease.Epoch || lease.Holder != w.lastLease.Holder || lease.Viewer != w.lastLease.Viewer
	moved := w.lastDisplay != display
	w.lastDisplay, w.lastLease = display, lease
	w.mu.Unlock()
	if changed {
		w.broadcast("display.lease", map[string]any{"profile_key": w.desktop.Home, "lease": lease.Public()})
	}
	if moved {
		w.broadcast("display.status", w.desktop.Snapshot())
	}
}

func displayWatcher(d botdesktop.Desktop) *gatewayChangeWatcher {
	gatewayWatchers.Lock()
	defer gatewayWatchers.Unlock()
	for _, w := range gatewayWatchers.active {
		if w.desktop == d {
			return w
		}
	}
	return nil
}
func notifyDisplay(d botdesktop.Desktop) {
	if w := displayWatcher(d); w != nil {
		w.pollDisplay()
	}
}
func broadcastDisplay(d botdesktop.Desktop, kind string, payload map[string]any) {
	if w := displayWatcher(d); w != nil {
		w.broadcast(kind, payload)
	}
}
