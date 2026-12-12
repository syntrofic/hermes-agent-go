package mcpadmin

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf16"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Pool is owned by one authenticated transport. Active turns retain a lease on
// an older generation when reload or disconnect retires its connections.
type Pool struct {
	reload     sync.Mutex
	mu         sync.Mutex
	generation atomic.Uint64
	current    *generation
	loading    string
	closed     bool
}
type generation struct {
	home, cwd, revision string
	signature           [32]byte
	result              *mcp.Result
	users               int
	retired             bool
}

func (g *generation) retire() *mcp.Result {
	if g == nil {
		return nil
	}
	g.retired = true
	if g.users == 0 {
		return g.result
	}
	return nil
}
func (pool *Pool) Close() {
	pool.mu.Lock()
	pool.closed = true
	old := pool.current.retire()
	pool.current = nil
	pool.mu.Unlock()
	old.Close()
}
func canonical(path string) string {
	if path == "" {
		path, _ = os.Getwd()
	}
	if v, err := filepath.EvalSymlinks(path); err == nil {
		path = v
	}
	v, _ := filepath.Abs(path)
	return v
}
func asciiJSON(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 127 {
			b.WriteRune(r)
		} else {
			for _, c := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(&b, "\\u%04x", c)
			}
		}
	}
	return b.String()
}
func sorted(v any) any {
	switch m := v.(type) {
	case *pyval.Map:
		out := pyval.NewMap()
		keys := append([]string(nil), m.Keys...)
		sort.Strings(keys)
		for _, k := range keys {
			out.Set(k, sorted(m.M[k]))
		}
		return out
	case []any:
		out := make([]any, len(m))
		for i, x := range m {
			out[i] = sorted(x)
		}
		return out
	}
	return v
}
func (p Scope) revision() string {
	cfg, e := config.LoadUser(p.configPath())
	if e != nil {
		return ""
	}
	m := pyval.NewMap()
	for _, k := range []string{"mcp", "mcp_servers", "tools"} {
		m.Set(k, sorted(cfg.M[k]))
	}
	return fmt.Sprintf("%x", sha1.Sum([]byte(asciiJSON(pyval.JSONDumps(m)))))[:12]
}
func (s *state) servers(cwd string, env func(string) string) ([]mcp.Server, [32]byte) {
	defs := make([]mcp.Server, 0, len(s.entries.Keys))
	h := sha256.New()
	for _, n := range s.entries.Keys {
		entry, _ := mcp.LookupServer(s.entries, n)
		srv := s.server(n, entry)
		srv.CWD = cwd
		// A portable plugin declaration must not borrow arbitrary launch secrets.
		if s.owners[n] != "" && (strings.Contains(pyval.JSONDumps(entry), "$"+"{") || !s.Allowed()) {
			continue
		}
		rendered := mcp.Interpolate(srv, env)
		fmt.Fprintf(h, "%q %q %q %q %q %q %q\n", n, pyval.JSONDumps(entry), rendered.URL, rendered.Command, rendered.Args, rendered.Headers, rendered.Env)
		if srv.Auth == "oauth" {
			fmt.Fprintf(h, "%q\n", s.storage(n).BoundAccessToken(n, rendered.URL))
		}
		defs = append(defs, srv)
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return defs, sum
}

func (p Scope) cachedStatus(srv mcp.Server, row Response) {
	row["needs_auth"] = false
	status, n := "configured", 0
	if !mcp.ServerEnabled(srv) {
		status = "disabled"
	}
	if pool := p.Pool; pool != nil && status != "disabled" {
		pool.mu.Lock()
		if g := pool.current; g != nil && g.home == canonical(p.Home) {
			if slices.Contains(g.result.Started, srv.Name) {
				status = "connected"
				n = g.result.Runtime.ToolCount(srv.Name)
			}
			for _, f := range g.result.Failed {
				if f.Name == srv.Name {
					status = "failed"
					if srv.Auth == "oauth" || strings.Contains(f.Reason, "401") {
						row["needs_auth"] = true
					}
				}
			}
		}
		if status == "configured" && pool.loading == canonical(p.Home) {
			status = "connecting"
		}
		pool.mu.Unlock()
	}
	row["status"], row["connected"], row["disabled"], row["tools"] = status, status == "connected", status == "disabled", n
}

const ConfirmMessage = "⚠️  /reload mcp invalidates the prompt cache (next message re-sends full input tokens). Reply `/reload mcp now` to proceed, or `/reload mcp always` to proceed and silence this prompt permanently."

func (p Scope) NeedsConfirmation() bool {
	cfg, e := config.LoadUser(p.configPath())
	return e != nil || mcp.ParseBoolish(obj(cfg.M["approvals"]).M["mcp_reload_confirm"], true)
}

func (p Scope) Reload(ctx context.Context, cwd, requested string, always bool) (Response, *Failure) {
	if !p.Allowed() {
		return nil, failure(5015, "MCP is disabled in safe mode")
	}
	pool := p.Pool
	if pool == nil {
		pool = &Pool{}
		defer pool.Close()
	}
	before := pool.generation.Load()
	pool.reload.Lock()
	defer pool.reload.Unlock()
	root, cwd := canonical(p.Home), canonical(cwd)
	pool.mu.Lock()
	if pool.closed {
		pool.mu.Unlock()
		return nil, failure(5015, "MCP connection is closed")
	}
	old := pool.current
	coalesced := old != nil && pool.generation.Load() > before && old.home == root && old.cwd == cwd && (requested == "" || requested == old.revision)
	pool.loading = root
	pool.mu.Unlock()
	defer func() { pool.mu.Lock(); pool.loading = ""; pool.mu.Unlock() }()
	out := Response{"status": "reloaded"}
	if coalesced {
		out["loaded_rev"], out["coalesced"] = old.revision, true
	} else {
		var next *generation
		for pass := 0; pass < 3; pass++ {
			if next != nil {
				next.result.Close()
			}
			st, err := p.load()
			if err != nil {
				return nil, err
			}
			env := p.env()
			defs, sig := st.servers(cwd, env)
			rev := p.revision()
			res := mcp.Discover(ctx, mcp.DiscoverOpts{Servers: defs, Getenv: env, SingleQuery: true})
			if ctx.Err() != nil {
				res.Close()
				return nil, failure(5015, "MCP reload interrupted")
			}
			next = &generation{home: root, cwd: cwd, result: res, revision: rev, signature: sig}
			check, err := p.load()
			if err != nil {
				res.Close()
				return nil, err
			}
			if _, after := check.servers(cwd, p.env()); after == sig && rev == p.revision() {
				break
			}
		}
		pool.mu.Lock()
		if pool.closed {
			pool.mu.Unlock()
			next.result.Close()
			return nil, failure(5015, "MCP connection is closed")
		}
		oldResult := pool.current.retire()
		pool.current = next
		pool.generation.Add(1)
		pool.mu.Unlock()
		oldResult.Close()
		out["loaded_rev"] = next.revision
	}
	if always {
		writeMu.Lock()
		e := config.WriteConfigKeys(p.configPath(), config.KV{Key: "approvals.mcp_reload_confirm", Value: false})
		writeMu.Unlock()
		if e != nil {
			return nil, failure(5015, "failed to persist mcp_reload_confirm=false")
		}
	}
	return out, nil
}

// OpenTurn re-evaluates server definitions and credential bindings on each
// turn. Only the connection, profile, cwd and current authorization can match.
func (p Scope) OpenTurn(ctx context.Context, cwd string, allow []string) (*mcp.Runtime, func()) {
	none := func() {}
	if !p.Allowed() {
		return nil, none
	}
	st, err := p.load()
	if err != nil {
		return nil, none
	}
	cwd = canonical(cwd)
	env := p.env()
	defs, sig := st.servers(cwd, env)
	if pool := p.Pool; pool != nil {
		pool.mu.Lock()
		g := pool.current
		if g != nil && g.home == canonical(p.Home) && g.cwd == cwd {
			if g.signature == sig && g.revision == p.revision() {
				g.users++
				pool.mu.Unlock()
				return g.result.Runtime.View(allow), sync.OnceFunc(func() {
					pool.mu.Lock()
					g.users--
					close := g.retired && g.users == 0
					pool.mu.Unlock()
					if close {
						g.result.Close()
					}
				})
			}
			stale := g.retire()
			pool.current = nil
			pool.mu.Unlock()
			stale.Close()
		} else {
			pool.mu.Unlock()
		}
	}
	result := mcp.Discover(ctx, mcp.DiscoverOpts{Servers: defs, Getenv: env, SingleQuery: true, AllowNames: allow})
	return result.Runtime, result.Close
}
