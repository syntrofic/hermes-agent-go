package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type peerClient struct{ name, profile, base, key string }

type peerRejection struct {
	status int
	detail string
	body   *pyval.Map
}

func (e *peerRejection) Error() string { return e.detail }

func peerObject(pairs ...any) *pyval.Map {
	obj := pyval.NewMap()
	for i := 0; i < len(pairs); i += 2 {
		obj.Set(pairs[i].(string), pairs[i+1])
	}
	return obj
}

func (p peerClient) request(path string, body map[string]any, idempotency string) (*pyval.Map, error) {
	method := http.MethodGet
	var raw []byte
	if body != nil {
		method = http.MethodPost
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, p.base+path, bytes.NewReader(raw))
	if err != nil {
		return nil, errors.New("invalid peer URL")
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "hermes-peer-dm")
	if idempotency != "" {
		req.Header.Set("Idempotency-Key", idempotency)
	}
	timeout := 30 * time.Second
	if strings.HasSuffix(path, "/chat") {
		timeout = 600 * time.Second
	}
	// Do not send the key or the message to a different origin on redirect.
	client := http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	const limit = 8 << 20
	raw, err = io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > limit {
		return nil, errors.New("peer response exceeds size limit")
	}
	var row *pyval.Map
	if json.Valid(raw) {
		val, _ := pyval.FromJSON(raw)
		row, _ = val.(*pyval.Map)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail := http.StatusText(response.StatusCode)
		if row != nil {
			item, _ := row.M["error"].(*pyval.Map)
			if text := authString(item, "message"); text != "" {
				detail = text
			}
		}
		return nil, &peerRejection{response.StatusCode, detail, row}
	}
	if row == nil {
		if !json.Valid(raw) {
			return nil, errors.New("Peer returned non-JSON response")
		}
		return nil, errors.New("Peer returned a non-object JSON response")
	}
	return row, nil
}

// Never guess /p/default when an old gateway cannot resolve an explicit /p/hermes.
func (p peerClient) unknownProfile() bool {
	_, err := p.request("/health", nil, "")
	var failure *peerRejection
	if !errors.As(err, &failure) || failure.status != 404 || failure.body == nil {
		return false
	}
	if code, ok := failure.body.M["code"]; ok {
		return code == "profile_unknown"
	}
	return failure.body.M["error"] == "Unknown or unconfigured profile"
}

func (p peerClient) failure(c *Ctx, err error) int {
	var failure *peerRejection
	detail := peerDisplay(strings.ReplaceAll(err.Error(), p.key, "<redacted>"))
	if errors.As(err, &failure) {
		fmt.Fprintf(c.Stderr, "Peer '%s' rejected the request (HTTP %d): %s\n", p.name, failure.status, detail)
	} else {
		fmt.Fprintf(c.Stderr, "Could not reach peer '%s': %s\n", p.name, detail)
	}
	return 1
}

func (p peerClient) ensureBotChat() (string, error) {
	list, err := p.request("/api/sessions?limit=200&title=Bot+Chat&include_hidden=1", nil, "")
	if err != nil {
		return "", err
	}
	rows, _ := list.M["data"].([]any)
	for _, value := range rows {
		session, _ := value.(*pyval.Map)
		if strings.TrimSpace(authString(session, "title")) == "Bot Chat" {
			if id := authString(session, "id"); id != "" {
				return id, nil
			}
		}
	}
	created, err := p.request("/api/sessions", map[string]any{"title": "Bot Chat", "source": "bot_peer_dm"}, "")
	if err != nil {
		var failure *peerRejection
		if errors.As(err, &failure) && failure.status == 400 && strings.Contains(strings.ToLower(failure.detail), "title") {
			return "", fmt.Errorf("Peer already has a 'Bot Chat' session but it is hidden and the peer's gateway is too old to expose hidden sessions to this lookup (HTTP 400: %s). Update the peer's hermes-agent, or unhide the session there: PATCH /api/sessions/<id> {\"hidden\": false}.", failure.detail)
		}
		return "", err
	}
	if nested, ok := created.M["session"].(*pyval.Map); ok {
		created = nested
	}
	for _, field := range []string{"id", "session_id"} {
		if id := authString(created, field); id != "" {
			return id, nil
		}
	}
	return "", errors.New("Peer did not return a session id for the new Bot Chat")
}

func (p peerClient) payload() *pyval.Map {
	var profile any
	if p.profile != "" {
		profile = p.profile
	}
	return peerObject("peer", p.name, "profile", profile)
}

func (p peerClient) safePayload(v any) any {
	switch row := v.(type) {
	case *pyval.Map:
		out := pyval.NewMap()
		for _, k := range row.Keys {
			out.Set(strings.ReplaceAll(k, p.key, "<redacted>"), p.safePayload(row.M[k]))
		}
		return out
	case []any:
		for i, element := range row {
			row[i] = p.safePayload(element)
		}
	case string:
		return strings.ReplaceAll(row, p.key, "<redacted>")
	}
	return v
}

func (p peerClient) emit(c *Ctx, payload *pyval.Map, lines ...string) int {
	if boolArg(c, "json") {
		fmt.Fprintln(c.Stdout, jsonDumpsASCII(p.safePayload(payload)))
		return 0
	}
	for _, line := range lines {
		fmt.Fprintln(c.Stdout, peerDisplay(strings.ReplaceAll(line, p.key, "<redacted>")))
	}
	return 0
}

func (p peerClient) control(c *Ctx, action string) int {
	id := strings.TrimSpace(strArg(c, "run_id"))
	if id == "" || id == "." || id == ".." {
		fmt.Fprintln(c.Stderr, "Run ID required.")
		return 2
	}
	path := "/v1/runs/" + url.PathEscape(id)
	var body map[string]any
	if action == "stop" {
		path += "/stop"
		body = map[string]any{}
	}
	row, err := p.request(path, body, "")
	if err != nil {
		return p.failure(c, err)
	}
	payload := p.payload()
	for _, k := range row.Keys {
		payload.Set(k, row.M[k])
	}
	status := authString(row, "status")
	if status == "" {
		status = "unknown"
	}
	lines := []string{id + ": " + status}
	if action != "stop" && !boolArg(c, "json") {
		if s := authString(row, "output"); s != "" {
			lines = append(lines, s)
		} else if msg := authString(row, "error"); msg != "" {
			fmt.Fprintln(c.Stderr, peerDisplay(strings.ReplaceAll(msg, p.key, "<redacted>")))
		}
	}
	return p.emit(c, payload, lines...)
}

func peerTurnAuthor() map[string]any {
	var raw map[string]any
	if json.Unmarshal([]byte(os.Getenv("HERMES_TURN_AUTHOR")), &raw) != nil {
		return nil
	}
	clean := func(v any) string {
		s, _ := v.(string)
		s = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || unicode.Is(unicode.Co, r) {
				return -1
			}
			return r
		}, s))
		if chars := []rune(s); len(chars) > 200 {
			return string(chars[:200])
		}
		return s
	}
	id, name := clean(raw["id"]), clean(raw["name"])
	if id == "" && name == "" {
		return nil
	}
	if origin := clean(raw["origin"]); origin != "" && strings.HasPrefix(id, "bot:") && !strings.Contains(id, "/") {
		id = clean("bot:" + origin + "/" + id[4:])
	}
	author := map[string]any{"id": nil, "name": nil, "is_bot": false}
	if id != "" {
		author["id"] = id
	}
	if name != "" {
		author["name"] = name
	}
	switch flag := raw["is_bot"].(type) {
	case bool:
		author["is_bot"] = flag
	case float64:
		author["is_bot"] = flag != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(flag)) {
		case "yes", "true", "1":
			author["is_bot"] = true
		}
	}
	if n, ok := raw["hops"].(float64); ok && n > 0 && n <= 1000 && n == float64(int(n)) {
		author["hops"] = int(n)
	}
	return author
}

func (p peerClient) durable() bool {
	caps, err := p.request("/v1/capabilities", nil, "")
	if err != nil {
		return false
	}
	features, _ := caps.M["features"].(*pyval.Map)
	if features == nil {
		return false
	}
	replay, _ := features.M["runs_idempotency"].(*pyval.Map)
	return replay != nil && replay.M["supported"] == true && replay.M["durable"] == true
}

func (p peerClient) turn(c *Ctx, action, message string) int {
	key := strArg(c, "idempotency_key")
	if action == "run" {
		if key == "" {
			buf := make([]byte, 16)
			_, _ = rand.Read(buf)
			buf[6] = (buf[6] & 15) | 64
			buf[8] = (buf[8] & 63) | 128
			key = fmt.Sprintf("peer-%x", buf)
		}
		key = strings.TrimSpace(key)
		if key == "" || utf8.RuneCountInString(key) > 255 || strings.ContainsAny(key, "\r\n\x00") {
			fmt.Fprintln(c.Stderr, "Idempotency key must be 1-255 characters without control newlines.")
			return 2
		}
		if !p.durable() {
			fmt.Fprintln(c.Stderr, "Warning: this peer does not advertise restart-durable run replay; keep the run ID and avoid blind retries after a gateway restart.")
		}
	}
	session, err := p.ensureBotChat()
	if err != nil {
		return p.failure(c, err)
	}
	body := map[string]any{}
	if author := peerTurnAuthor(); author != nil {
		body["author"] = author
	}
	payload := p.payload()
	payload.Set("session_id", session)
	if action == "run" {
		body["input"] = message
		body["session_id"] = session
		result, err := p.request("/v1/runs", body, key)
		if err != nil {
			return p.failure(c, err)
		}
		id, status := authString(result, "run_id"), authString(result, "status")
		if id == "" {
			fmt.Fprintf(c.Stderr, "Peer '%s' did not return a run ID.\n", p.name)
			return 1
		}
		if status == "" {
			status = "started"
		}
		replayed := result.M["replayed"] == true
		payload.Set("run_id", id)
		payload.Set("status", status)
		payload.Set("idempotency_key", key)
		payload.Set("replayed", replayed)
		if replayed {
			status += " (replayed)"
		}
		return p.emit(c, payload, id+": "+status, "session_id: "+session, "idempotency_key: "+key)
	}
	body["message"] = message
	row, err := p.request("/api/sessions/"+url.PathEscape(session)+"/chat", body, "")
	if err != nil {
		if os.IsTimeout(err) {
			fmt.Fprintf(c.Stderr, "Peer '%s' may still be answering the message in its Bot Chat (session %s). Do NOT resend.\n", p.name, peerDisplay(strings.ReplaceAll(session, p.key, "<redacted>")))
			return 1
		}
		return p.failure(c, err)
	}
	if returned := authString(row, "session_id"); returned != "" {
		session = returned
		payload.Set("session_id", session)
	}
	if row.M["object"] == "hermes.session.chat.queued" {
		status := authString(row, "status")
		if status == "" {
			status = "queued"
		}
		payload.Set("status", status)
		payload.Set("delivery_id", row.M["delivery_id"])
		return p.emit(c, payload, fmt.Sprintf("Peer '%s' has its Bot Chat open, so the message went into that chat (session %s) and is answered there. The reply cannot come back on this call. Do NOT resend.", p.name, session))
	}
	msg, _ := row.M["message"].(*pyval.Map)
	reply := peerReply(authString(msg, "content"))
	payload.Set("reply", reply)
	if reply == "" {
		reply = "(no reply)"
	}
	return p.emit(c, payload, reply)
}

func peerReply(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	switch strings.ToUpper(strings.TrimSpace(lines[len(lines)-1])) {
	case "[SILENT]", "SILENT", "NO_REPLY", "NO REPLY", "[静默]", "静默", "[沉默]", "沉默", "[审核]", "审核":
		return strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n"))
	}
	return text
}
