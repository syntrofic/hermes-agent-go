package tuigateway

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("display.status", displayHandler("status"))
	Register("display.thumbnail", displayHandler("thumbnail"))
	Register("display.start", displayHandler("start"))
	Register("display.stop", displayHandler("stop"))
	Register("display.observe", displayHandler("observe"))
	Register("display.lease.acquire", displayHandler("acquire"))
	Register("display.lease.release", displayHandler("release"))
	Register("display.switchSandboxImage", displayHandler("switch"))
	Register("display.install", displayHandler("install"))
}

const displayErr = 5300
const foreignViewer = "viewer_id was not minted for this connection; call display.observe first"

func (t *transport) myViewer(id string) bool {
	if t == nil || id == "" {
		return false
	}
	t.viewerMu.Lock()
	defer t.viewerMu.Unlock()
	_, ok := t.viewers[id]
	return ok
}

func (t *transport) mintViewer(requested string) (string, error) {
	if t == nil {
		return "", errors.New("display streaming is unavailable on this connection")
	}
	if t.myViewer(requested) {
		return requested, nil
	}
	t.viewerMu.Lock()
	defer t.viewerMu.Unlock()
	if len(t.viewers) >= 128 {
		return "", errors.New("too many open viewers")
	}
	if t.viewers == nil {
		t.viewers = make(map[string]struct{})
	}
	var raw [16]byte
	rand.Read(raw[:])
	id := base64.RawURLEncoding.EncodeToString(raw[:])
	t.viewers[id] = struct{}{}
	return id, nil
}

func displayHandler(operation string) Handler {
	return func(c Conn, id any, p map[string]any) any {
		desktop := botdesktop.New(home.Dir())
		if name := strings.TrimSpace(strOrEmpty(p["profile"])); name != "" && name != "current" {
			resolved, valid := projectHome(name)
			if !valid || botdesktop.New(resolved) != desktop {
				return Err(id, 4064, "profile '"+name+"' not found")
			}
		}
		ctx := context.Background()
		if c.transport != nil {
			ctx = c.transport.ctx
		}
		force := p["force"] == true
		privileged := c.LocalOperator && c.OwnerCapabilities == nil
		if !privileged && (operation == "start" || operation == "stop" || operation == "install" || operation == "switch" || force) {
			return refused(id, "permission_denied", "")
		}
		mismatch := func(msg string) any { return ErrData(id, displayErr, msg, map[string]any{"code": "viewer_mismatch"}) }
		viewer := strings.TrimSpace(strOrEmpty(p["viewer_id"]))
		switch operation {
		case "status":
			return OK(id, desktop.Snapshot())
		case "thumbnail":
			return OK(id, desktop.Thumbnail(ctx))
		case "start":
			if err := desktop.Start(ctx); err != nil {
				return Err(id, displayErr, err.Error())
			}
			return OK(id, desktop.Snapshot())
		case "stop":
			stopped, err := desktop.Stop(force)
			if errors.Is(err, botdesktop.HumanControl) {
				return mismatch(err.Error())
			}
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			result := desktop.Snapshot()
			result["stopped"] = stopped
			return OK(id, result)
		case "observe":
			if desktop.Socket() == "" {
				return Err(id, displayErr, "this profile's Bot Desktop is not running; call display.start first")
			}
			viewer, err := c.transport.mintViewer(viewer)
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			ticket, err := botdesktop.Issue(ctx, desktop, viewer)
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			result := desktop.Snapshot()
			result["ticket"], result["viewer_id"], result["path"] = ticket, viewer, "/api/display/ws"
			return OK(id, result)
		case "acquire", "release":
			take := operation == "acquire"
			if take && viewer == "" {
				return Err(id, displayErr, "viewer_id required")
			}
			if viewer != "" && (take || !force) && !c.transport.myViewer(viewer) {
				return mismatch(foreignViewer)
			}
			lease, changed, err := desktop.Transition(viewer, strOrEmpty(p["reason"]), take, force)
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			if !take && viewer == "" && lease.Holder == botdesktop.Human {
				return mismatch("viewer_id required to release another viewer's lease (or pass force: true)")
			}
			if changed && c.transport != nil {
				c.transport.workers.Add(1)
				go func() { defer c.transport.workers.Done(); notifyDisplay(desktop) }()
			}
			return OK(id, map[string]any{"lease": lease.Public()})
		case "switch":
			image, err := desktop.SwitchSandboxImage(ctx, p["approve"] != false)
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			result := desktop.Snapshot()
			result["docker_image"] = image
			return OK(id, result)
		case "install":
			if c.transport == nil {
				return refused(id, "permission_denied", "")
			}
			command, run, err := desktop.PrepareInstall(ctx)
			if err != nil {
				return Err(id, displayErr, err.Error())
			}
			c.transport.workers.Add(1)
			go func() {
				defer c.transport.workers.Done()
				code := run(func(line string) {
					broadcastDisplay(desktop, "display.install.log", map[string]any{"profile_key": desktop.Home, "line": line})
				})
				broadcastDisplay(desktop, "display.install.done", map[string]any{"profile_key": desktop.Home, "code": code, "status": desktop.Snapshot()})
			}()
			return OK(id, map[string]any{"profile_key": desktop.Home, "started": true, "command": command})
		}
		return Err(id, displayErr, "unknown display operation")
	}
}
