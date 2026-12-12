package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type sessionGateway struct {
	socket *websocket.Conn
	next   int
}

type sessionRefusal struct{ reason, field, detail string }

func (r *sessionRefusal) Error() string { return r.reason }

var gatewayReason = regexp.MustCompile(`^[A-Za-z0-9_]{1,80}$`)
var sessionDisconnected = errors.New("Gateway disconnected; turn outcome is unknown. Resume the printed session ID to check whether it completed or was interrupted; do not resend the work.")

// Use only the explicit WebSocket or the verified owner for this profile.
// The managed owner grants a single-use ticket on its private channel.
func connectSessionGateway(max int64) (*sessionGateway, error) {
	target := strings.TrimSpace(os.Getenv("HERMES_TUI_GATEWAY_URL"))
	var protocols []string
	if target != "" {
		parsed, err := url.Parse(target)
		if err != nil || parsed.Hostname() == "" || parsed.Scheme != "ws" && parsed.Scheme != "wss" {
			return nil, errors.New("Invalid explicit gateway WebSocket URL; no local fallback")
		}
	} else {
		result, err := gatewayattach.Attach(home.Dir(), true, false, 5*time.Second)
		if err != nil {
			return nil, err
		}
		if result.Ticket == "" || result.Receipt.Endpoint == nil {
			return nil, errors.New(gatewayattach.FailureMessage(result.Receipt))
		}
		target, protocols = gatewayattach.WSTarget(*result.Receipt.Endpoint, result.Ticket)
	}
	return dialSessionGateway(target, protocols, max)
}

func dialSessionGateway(target string, protocols []string, max int64) (*sessionGateway, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	socket, _, err := websocket.Dial(ctx, target, &websocket.DialOptions{HTTPClient: client, Subprotocols: protocols})
	if err != nil {
		return nil, errors.New("Gateway connection failed; no local fallback")
	}
	if len(protocols) > 0 && socket.Subprotocol() != gatewayattach.WSProtocol {
		socket.CloseNow()
		return nil, errors.New("Gateway protocol mismatch; update/restart required")
	}
	socket.SetReadLimit(max)
	return &sessionGateway{socket: socket}, nil
}

func gatewayText(v any) string { s, _ := v.(string); return s }

func (g *sessionGateway) call(method string, params map[string]any) (map[string]any, error) {
	return g.callTimeout(method, params, 30*time.Second)
}

func (g *sessionGateway) callTimeout(method string, params map[string]any, timeout time.Duration) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	g.next++
	data, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": g.next, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	if err = g.socket.Write(ctx, websocket.MessageText, data); err != nil {
		return nil, sessionDisconnected
	}
	for {
		_, data, err := g.socket.Read(ctx)
		if err != nil {
			return nil, sessionDisconnected
		}
		var frame struct {
			ID     int            `json:"id"`
			Result map[string]any `json:"result"`
			Error  *struct {
				Message string
				Data    map[string]any
			} `json:"error"`
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		if dec.Decode(&frame) != nil || frame.ID != g.next {
			continue
		}
		if fault := frame.Error; fault != nil {
			reason := fault.Message
			if !gatewayReason.MatchString(reason) {
				reason = gatewayText(fault.Data["reason"])
			}
			if !gatewayReason.MatchString(reason) {
				reason = "request_failed"
			}
			short := func(key string) string {
				s := gatewayText(fault.Data[key])
				if len([]rune(s)) > 200 {
					return ""
				}
				return browseClean(s)
			}
			return nil, &sessionRefusal{reason, short("field"), short("detail")}
		}
		return frame.Result, nil
	}
}

func sessionCommandError(c *Ctx, err error) int { fmt.Fprintln(c.Stderr, "Error:", err); return 1 }

func cmdSessionsDiscard(c *Ctx) int {
	g, err := connectSessionGateway(8 << 20)
	if err != nil {
		return sessionCommandError(c, err)
	}
	defer g.socket.CloseNow()
	ref := strArg(c, "session")
	var snapshot map[string]any
	for _, key := range []string{"session_id", "title"} {
		snapshot, err = g.call("session.resume", map[string]any{key: ref})
		if err == nil {
			break
		}
		if err.Error() != "not_found" {
			return sessionCommandError(c, err)
		}
	}
	if err != nil {
		return sessionCommandError(c, fmt.Errorf("No session found matching '%s'. Use 'hermes sessions list' to see available sessions.", ref))
	}
	id := gatewayText(snapshot["session_id"])
	if id == "" {
		id = gatewayText(snapshot["stored_session_id"])
	}
	if id == "" {
		return sessionCommandError(c, errors.New("invalid session receipt"))
	}
	requested := listArgStrings(c, "admission")
	missing := map[string]bool{}
	for _, value := range requested {
		missing[value] = true
	}
	var chosen []map[string]any
	pending, _ := snapshot["pending"].([]any)
	for _, item := range pending {
		row, _ := item.(map[string]any)
		admission := gatewayText(row["admission_id"])
		if row["status"] == "unknown" && (len(requested) == 0 || missing[admission]) {
			if admission == "" || row["execution_generation"] == nil {
				return sessionCommandError(c, errors.New("invalid unknown admission"))
			}
			chosen = append(chosen, row)
			delete(missing, admission)
		}
	}
	if len(missing) > 0 {
		return sessionCommandError(c, fmt.Errorf("Not an unknown (lost) admission of this session: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ", ")))
	}
	if len(chosen) == 0 {
		fmt.Fprintf(c.Stdout, "Nothing to discard: session %s has no unknown admission.\n", browseClean(id))
		return 0
	}
	if !boolArg(c, "yes") {
		if !stdinIsTTY(c.Stdin) {
			fmt.Fprintln(c.Stderr, "Refusing to discard without confirmation on a non-interactive stdin; pass --yes.")
			return 2
		}
		fmt.Fprintf(c.Stdout, "Discard %d lost turn(s) on session %s? They are acknowledged, not replayed.\n", len(chosen), browseClean(id))
		for _, row := range chosen {
			fmt.Fprintln(c.Stdout, " ", browseClean(gatewayText(row["admission_id"])))
		}
		fmt.Fprint(c.Stdout, "Proceed? [y/N] ")
		ans, _ := bufio.NewReader(c.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			fmt.Fprintln(c.Stdout, "Cancelled; nothing was discarded.")
			return 1
		}
	}
	for _, row := range chosen {
		_, err = g.call("prompt.resolve_unknown", map[string]any{"session_id": id, "admission_id": row["admission_id"], "execution_generation": row["execution_generation"]})
		if err != nil {
			return sessionCommandError(c, err)
		}
		fmt.Fprintln(c.Stdout, "Discarded", browseClean(gatewayText(row["admission_id"])))
	}
	return 0
}

func cmdSessionsAdopt(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	display := home.Display() + "/state.db"
	if !store.Exists(path) {
		fmt.Fprintf(c.Stdout, "No session database at %s (nothing to adopt).\n", display)
		return 0
	}
	db, err := store.OpenReadOnly(path)
	var candidates []store.Session
	if err == nil {
		candidates, err = db.AdoptableSessions()
		db.Close()
	}
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "database is locked") {
			return sessionCommandError(c, fmt.Errorf("%s is locked by another program. Close that program, then run this command again.", display))
		}
		if strings.Contains(msg, "no such table") || strings.Contains(msg, "no such column") {
			return sessionCommandError(c, fmt.Errorf("%s is from an older Hermes and has not been upgraded (%v). Run `hermes sessions repair` to upgrade it (it makes a backup first), then run this command again.", display, err))
		}
		return sessionCommandError(c, fmt.Errorf("could not read %s (%v). Run `hermes sessions repair` to check it.", display, err))
	}
	if len(candidates) == 0 {
		fmt.Fprintln(c.Stdout, "Nothing to adopt: every local chat in this profile already belongs to its gateway.")
		return 0
	}
	counts := map[string]int{}
	for _, r := range candidates {
		counts[r.Source]++
	}
	var labels []string
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		labels = append(labels, fmt.Sprintf("%d %s", counts[k], browseClean(k)))
	}
	fmt.Fprintf(c.Stdout, "%d pre-gateway chat(s) to adopt (%s).\n", len(candidates), strings.Join(labels, ", "))
	if boolArg(c, "dry_run") {
		fmt.Fprintln(c.Stdout, "Dry run: nothing was adopted.")
		return 0
	}
	g, err := connectSessionGateway(384 << 20)
	if err != nil {
		return sessionCommandError(c, err)
	}
	defer g.socket.CloseNow()
	adopted := 0
	skipped := map[string]int{}
	for i, row := range candidates {
		snapshot, err := g.call("session.resume", map[string]any{"session_id": row.ID})
		var refusal *sessionRefusal
		if errors.As(err, &refusal) {
			why := "refused by the gateway"
			switch refusal.reason {
			case "launch_credentials_unavailable":
				why = "its saved model route is gone; open it once and pick a model"
			case "not_found":
				why = "not adoptable here (another identity or profile owns it)"
			default:
				if refusal.field != "" && refusal.detail != "" {
					why = refusal.field + ": " + refusal.detail
				}
			}
			skipped[refusal.reason+" ("+why+")"]++
			continue
		}
		if err != nil {
			return sessionCommandError(c, err)
		}
		id := gatewayText(snapshot["session_id"])
		if id == "" {
			id = row.ID
		}
		if snapshot["subscription_id"] == nil {
			return sessionCommandError(c, errors.New("invalid session receipt"))
		}
		if _, err = g.call("session.detach", map[string]any{"session_id": id, "subscription_id": snapshot["subscription_id"]}); err != nil {
			return sessionCommandError(c, err)
		}
		adopted++
		if (i+1)%25 == 0 {
			fmt.Fprintf(c.Stdout, "  %d/%d …\n", i+1, len(candidates))
		}
	}
	fmt.Fprintf(c.Stdout, "Adopted %d chat(s).\n", adopted)
	for _, reason := range slices.Sorted(maps.Keys(skipped)) {
		fmt.Fprintf(c.Stdout, "Skipped %d: %s.\n", skipped[reason], reason)
	}
	return 0
}

func init() {
	Register("sessions discard", cmdSessionsDiscard)
	Register("sessions adopt", cmdSessionsAdopt)
}
