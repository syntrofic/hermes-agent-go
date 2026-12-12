package server

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/syntrofic/hermes-agent-go/internal/learning"
)

func (s *Server) handleLearning(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	fail := func(status int, msg string) { writeJSON(w, status, map[string]string{"detail": msg}) }
	var req struct {
		ID      *string `json:"id"`
		Content *string `json:"content"`
		Profile string  `json:"profile"`
	}
	graph := r.URL.Path == "/api/learning/graph"
	query := r.URL.Query()
	profile := query.Get("profile")
	switch {
	case r.Method == http.MethodGet:
		if query.Has("id") {
			id := query.Get("id")
			req.ID = &id
		}
	case !graph && (r.Method == http.MethodDelete || r.Method == http.MethodPut):
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20))
		if err := d.Decode(&req); err != nil || d.Decode(new(any)) != io.EOF {
			fail(422, "Invalid request body")
			return
		}
		if req.Profile != "" {
			profile = req.Profile
		}
		if r.Method == http.MethodDelete {
			req.Content = nil
		} else if req.Content == nil {
			fail(422, "content is required")
			return
		}
	default:
		fail(405, "Method Not Allowed")
		return
	}
	if !graph && req.ID == nil {
		fail(422, "id is required")
		return
	}
	scope, status, problem := resolveDashboardProfile(profile, true)
	if status != 0 {
		writeJSON(w, status, problem)
		return
	}
	if graph {
		writeJSON(w, 200, learning.Build(scope.Home))
		return
	}
	if r.Method == http.MethodGet {
		node, err := learning.Lookup(scope.Home, *req.ID)
		if err != nil {
			fail(404, err.Error())
			return
		}
		writeJSON(w, 200, node)
		return
	}
	msg, err := learning.Mutate(scope.Home, *req.ID, req.Content)
	if err != nil {
		fail(400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": msg})
}
