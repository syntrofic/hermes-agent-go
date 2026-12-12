package botdesktop

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type viewerGrant struct {
	viewer  string
	epoch   uint64
	expires time.Time
}

// Bridge is private to one gateway origin and profile. Native and browser
// listeners must not share a ticket namespace or a sign-out generation.
type Bridge struct {
	desktop      Desktop
	addr, origin string
	mu           sync.Mutex
	epoch        uint64
	pending      map[string]viewerGrant
	live         map[*websocket.Conn]context.CancelFunc
	connect      func(context.Context) (net.Conn, error)
}
type admission struct {
	bridge     *Bridge
	generation uint64
}
type admissionKey struct{}

func NewBridge(home, addr, origin string) *Bridge {
	d := New(home)
	b := &Bridge{desktop: d, addr: addr, origin: origin, pending: map[string]viewerGrant{}, live: map[*websocket.Conn]context.CancelFunc{}}
	b.connect = func(ctx context.Context) (net.Conn, error) {
		path := d.Socket()
		if path == "" {
			return nil, errors.New("desktop unavailable")
		}
		return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", path)
	}
	return b
}

// Admit pins a parent gateway socket's generation at authentication time.
func (b *Bridge) Admit(ctx context.Context) context.Context {
	b.mu.Lock()
	defer b.mu.Unlock()
	return context.WithValue(ctx, admissionKey{}, admission{b, b.epoch})
}

func Issue(ctx context.Context, desktop Desktop, viewer string) (string, error) {
	a, ok := ctx.Value(admissionKey{}).(admission)
	if !ok || a.bridge.desktop != desktop || viewer == "" {
		return "", errors.New("display streaming is unavailable on this connection")
	}
	b := a.bridge
	b.mu.Lock()
	defer b.mu.Unlock()
	if ctx.Err() != nil || a.generation != b.epoch {
		return "", errors.New("display authorization expired")
	}
	now := time.Now()
	for key, g := range b.pending {
		if !now.Before(g.expires) {
			delete(b.pending, key)
		}
	}
	if len(b.pending) >= 128 {
		return "", errors.New("too many pending display tickets")
	}
	token := random(32)
	b.pending[digest(token)] = viewerGrant{viewer, b.epoch, now.Add(30 * time.Second)}
	return token, nil
}

func (b *Bridge) redeem(token string) (viewerGrant, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := digest(token)
	grant, ok := b.pending[key]
	delete(b.pending, key)
	return grant, ok && grant.epoch == b.epoch && time.Now().Before(grant.expires)
}

func (b *Bridge) Revoke() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	b.epoch++
	clear(b.pending)
	sockets := b.live
	b.live = map[*websocket.Conn]context.CancelFunc{}
	b.mu.Unlock()
	for ws, cancel := range sockets {
		cancel()
		_ = ws.CloseNow()
	}
	return len(sockets)
}

func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	origins := r.Header.Values("Origin")
	originOK := b.origin == "" && len(origins) == 0 || b.origin != "" && len(origins) == 1 && origins[0] == b.origin
	if err != nil || !net.ParseIP(ip).IsLoopback() || r.Host != b.addr || r.Method != "GET" || r.URL.Path != "/api/display/ws" || !originOK || r.URL.IsAbs() || r.ContentLength != 0 {
		http.Error(w, "forbidden", 403)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["display_ticket"]) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	g, ok := b.redeem(q.Get("display_ticket"))
	if !ok {
		http.Error(w, "unauthorized", 401)
		return
	}
	upstream, err := b.connect(r.Context())
	if err != nil {
		http.Error(w, "desktop unavailable", 503)
		return
	}
	defer upstream.Close()
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	b.mu.Lock()
	if g.epoch != b.epoch {
		b.mu.Unlock()
		return
	}
	b.live[ws] = cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.live, ws)
		b.mu.Unlock()
		_, _, _ = b.desktop.Transition(g.viewer, "", false, false)
	}()
	bridgeRFB(ctx, b.desktop, g.viewer, ws, upstream)
}

func bridgeRFB(parent context.Context, d Desktop, viewer string, ws *websocket.Conn, upstream net.Conn) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	ws.SetReadLimit(1 << 20)
	held := func() bool { l := d.Lease(); return l.Holder == Human && l.Viewer == viewer }
	filter := NewFilter(held)
	lastTouch := time.Now()
	_ = d.Touch()
	var workers sync.WaitGroup
	workers.Add(3)
	go func() {
		defer workers.Done()
		defer cancel()
		buf := make([]byte, 65536)
		for {
			n, err := upstream.Read(buf)
			if n > 0 {
				out, stop := context.WithTimeout(ctx, 15*time.Second)
				e := ws.Write(out, websocket.MessageBinary, buf[:n])
				stop()
				if e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer cancel()
		for {
			kind, b, err := ws.Read(ctx)
			if err != nil || kind != websocket.MessageBinary {
				return
			}
			out, err := filter.Feed(b)
			if err != nil {
				return
			}
			if len(out) > 0 {
				_ = upstream.SetWriteDeadline(time.Now().Add(15 * time.Second))
				if _, err := upstream.Write(out); err != nil {
					return
				}
			}
			if time.Since(lastTouch) >= time.Minute {
				_ = d.Touch()
				lastTouch = time.Now()
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer cancel()
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		wasHeld := held()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				l := d.Lease()
				switch {
				case l.Holder != Human:
					wasHeld = false
				case l.Viewer == viewer:
					wasHeld = true
				case wasHeld:
					_ = ws.Close(4000, "control-taken")
					return
				}
			}
		}
	}()
	<-ctx.Done()
	_ = upstream.Close()
	_ = ws.CloseNow()
	workers.Wait()
}
