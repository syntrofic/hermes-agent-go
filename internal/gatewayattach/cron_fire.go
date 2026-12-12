package gatewayattach

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
)

// ForwardCronFire uses the private control channel exclusively. It never
// forwards a bearer to the API origin or a configured public endpoint.
func ForwardCronFire(dir, id, token, fireAt string) (int, map[string]any) {
	home, e := canonicalHome(dir)
	if e != nil {
		return 0, nil
	}
	params := map[string]any{"home": home, "job_id": id, "token": token}
	if fireAt != "" {
		params["fire_at"] = fireAt
	}
	req, e := json.Marshal(map[string]any{"protocol": 1, "verb": "cron-fire", "id": 1, "params": params})
	if e != nil {
		return 0, nil
	}
	conn, e := connectPrivate(home, 10*time.Second)
	if e != nil {
		return 0, nil
	}
	defer conn.Close()
	uid, ok := peerUID(conn)
	if !ok || uid != os.Getuid() {
		return 0, nil
	}
	deadline := time.Now().Add(10 * time.Second)
	if conn.SetDeadline(deadline) != nil {
		return 0, nil
	}
	if _, e = conn.Write(append(req, '\n')); e != nil {
		return 0, nil
	}
	raw, e := readLineLimited(conn, deadline, 65536)
	if e != nil {
		return 0, nil
	}
	var reply struct {
		OK     bool
		ID     int
		Result struct {
			Status int
			Body   map[string]any
		}
	}
	if json.Unmarshal(raw, &reply) != nil || !reply.OK || reply.ID != 1 || reply.Result.Body == nil || reply.Result.Status < 200 || reply.Result.Status > 599 {
		return 0, nil
	}
	return reply.Result.Status, reply.Result.Body
}

func cronFireVerb(ctx context.Context, home string, tickets *TicketStore) func(map[string]any) map[string]any {
	return func(p map[string]any) map[string]any {
		token, _ := p["token"].(string)
		id, _ := p["job_id"].(string)
		fireAt, _ := p["fire_at"].(string)
		answer := func(status int, key, value string) map[string]any {
			body := map[string]any{key: value}
			if id != "" && status != 401 {
				body["job_id"] = id
			}
			return map[string]any{"status": status, "body": body}
		}
		if p["home"] != home {
			return answer(503, "error", "profile not served by this gateway; retry")
		}
		if !cron.VerifyFireToken(ctx, home, token) {
			return answer(401, "error", "invalid fire token")
		}
		if id == "" {
			return answer(400, "error", "missing job_id")
		}
		if estop.Engaged(home) {
			return answer(503, "error", "hermes is paused (ESTOP)")
		}
		store := cron.NewStore(home)
		store.Location = time.Local
		if tickets != nil {
			tickets.connected()
			defer tickets.disconnected()
		}
		accepted, e := store.AdmitFire(ctx, id, fireAt, nil)
		if e != nil {
			return answer(503, "error", "cron fire admission failed")
		}
		if !accepted {
			return answer(200, "status", "duplicate")
		}
		return answer(202, "status", "accepted")
	}
}
