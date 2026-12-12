package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

type SessionMutation func(string, store.GatewayMutation) (map[string]any, error)

const upgradeForSessionEdits = "client_upgrade_required: this app is out of sync (different versions) with the Hermes backend; update the app to edit sessions"

type sessionUpdate struct {
	Profile    string  `json:"profile"`
	RequestID  *string `json:"request_id"`
	Revision   *int64  `json:"expected_revision"`
	Generation *int64  `json:"expected_generation"`
	Sessions   []any   `json:"sessions"`
	Title      *string `json:"title"`
	Pinned     *bool   `json:"pinned"`
	Hidden     *bool   `json:"hidden"`
	Archived   *bool   `json:"archived"`
	Unread     *bool   `json:"unread"`
}

func (s *Server) handleSessionEdit(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	fail := func(code int, reason string) { writeJSON(w, code, map[string]string{"detail": reason}) }
	var body sessionUpdate
	key := r.PathValue("session_id")
	edit := store.GatewayMutation{SessionID: key, Payload: map[string]any{}}
	switch {
	case key != "" && r.Method == http.MethodDelete:
		q := r.URL.Query()
		body.Profile = q.Get("profile")
		if q.Has("request_id") {
			request := q.Get("request_id")
			body.RequestID = &request
		}
		for name, dst := range map[string]**int64{"expected_revision": &body.Revision, "expected_generation": &body.Generation} {
			if !q.Has(name) {
				continue
			}
			n, err := strconv.ParseInt(q.Get(name), 10, 64)
			if err != nil {
				writeJSON(w, 422, fastapiIntParse(name, q.Get(name)))
				return
			}
			*dst = &n
		}
		edit.Operation = "delete"
	case key != "" && r.Method == http.MethodPatch || key == "" && r.Method == http.MethodPost:
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 25<<20))
		dec.UseNumber()
		err := dec.Decode(&body)
		if err == nil && dec.Decode(new(any)) != io.EOF {
			err = errors.New("trailing data")
		}
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			fail(413, "Session import too large")
			return
		}
		if key == "" {
			if err != nil || len(body.Sessions) == 0 {
				fail(400, "Invalid session import payload")
				return
			}
			row, _ := body.Sessions[0].(map[string]any)
			edit.SessionID, _ = row["id"].(string)
			edit.Operation = "import"
			edit.Payload["sessions"] = body.Sessions
		} else {
			if err != nil {
				fail(422, "Invalid session update")
				return
			}
			edit.Operation = "sidebar"
			if body.Title != nil {
				edit.Payload["title"] = *body.Title
			}
			for name, flag := range map[string]*bool{"pinned": body.Pinned, "archived": body.Archived, "hidden": body.Hidden, "unread": body.Unread} {
				if flag != nil {
					edit.Payload[name] = *flag
				}
			}
		}
	default:
		http.Error(w, "method not allowed", 405)
		return
	}
	scope, code, problem := resolveDashboardProfile(body.Profile, true)
	if code != 0 {
		writeJSON(w, code, problem)
		return
	}
	if body.RequestID == nil && body.Revision == nil && body.Generation == nil {
		fail(409, upgradeForSessionEdits)
		return
	}
	if body.RequestID == nil || body.Revision == nil {
		fail(409, "mutation_identity_required")
		return
	}
	if s.mutateSession == nil {
		fail(503, "session_authority_unavailable")
		return
	}
	edit.RequestID, edit.Revision, edit.Generation = *body.RequestID, *body.Revision, body.Generation
	result, err := s.mutateSession(scope.Home, edit)
	if err != nil {
		var refusal *store.AuthorityRefusal
		if !errors.As(err, &refusal) {
			fail(503, "storage_unavailable")
			return
		}
		code := 409
		switch refusal.Reason {
		case "permission_denied", "profile_mismatch":
			code = 403
		case "invalid_params":
			code = 400
		case "not_found":
			code = 404
		case "runtime_draining", "gateway_draining", "storage_unavailable":
			code = 503
		}
		fail(code, refusal.Reason)
		return
	}
	if edit.Operation == "delete" {
		var ids []string
		switch rows := result["deleted_ids"].(type) {
		case []string:
			ids = rows
		case []any:
			for _, raw := range rows {
				if v, ok := raw.(string); ok {
					ids = append(ids, v)
				}
			}
		}
		store.RemoveSessionFiles(filepath.Join(scope.Home, "sessions"), ids)
	}
	result["ok"] = true
	writeJSON(w, 200, result)
}
