package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDashboardAuthMatchOfficial(t *testing.T) {
	p10bHome(t)
	h := (&Server{token: fixtureToken}).Handler()
	b, err := os.ReadFile("testdata/dashboard_auth.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string][]any
	if err := json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	for name, method := range map[string]string{"me": "GET", "providers": "GET", "ws-ticket": "POST"} {
		target := "/api/auth/" + name
		resp := dashboardSettingsCall(h, method, target, fixtureToken, "")
		var got any
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual([]any{float64(resp.Code), got}, fixture[name]) {
			t.Errorf("official %s response mismatch", name)
		}
		if name != "providers" && dashboardSettingsCall(h, method, target, "", "").Code != 401 {
			t.Fatal("missing token accepted")
		}
	}
	if dashboardSettingsCall(Handler(), "GET", "/api/auth/me", fixtureToken, "").Code != 401 {
		t.Fatal("empty server credential accepted")
	}
}

func TestDashboardAuthSingleUse(t *testing.T) {
	p10bHome(t)
	s := &Server{authRequired: true, token: fixtureToken, host: "127.0.0.1"}
	h := s.Handler()
	session := DashboardSession{UserID: "fixture-id", Provider: "fixture", ExpiresAt: time.Now().Unix() + 120}
	if dashboardSettingsCall(h, "GET", "/api/auth/me", fixtureToken, "").Code != 401 {
		t.Fatal("loopback token accepted behind login gate")
	}
	if dashboardSettingsCall(h, "GET", "/api/config/raw", fixtureToken, "").Code != 401 {
		t.Fatal("local configuration exposed behind login gate")
	}
	call := func(method, path string) *httptest.ResponseRecorder {
		resp := httptest.NewRecorder()
		req := WithDashboardSession(httptest.NewRequest(method, path, nil), session)
		h.ServeHTTP(resp, req)
		return resp
	}
	var got DashboardSession
	resp := call("GET", "/api/auth/me")
	if call("GET", "/api/config/raw").Code != 200 {
		t.Fatal("verified login denied access to config")
	}
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &got) != nil || got != session {
		t.Fatal("verified identity")
	}
	resp = call("POST", "/api/auth/ws-ticket")
	var grant struct {
		Ticket string
		TTL    int `json:"ttl_seconds"`
	}
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &grant) != nil || grant.Ticket == "" || grant.TTL != 30 {
		t.Fatal("missing ws ticket")
	}
	if other := (&Server{}); other.wsTickets.consume(grant.Ticket, time.Now()) {
		t.Fatal("grant crossed listener")
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1/api/ws?ticket="+grant.Ticket, nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("Origin", "https://other.invalid")
	if s.wsUpgradeReject(req) != WSCloseForbidden {
		t.Fatal("foreign origin")
	}
	req.Header.Del("Origin")
	var wg sync.WaitGroup
	var succeeded atomic.Int64
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.wsUpgradeReject(req) == 0 {
				succeeded.Add(1)
			}
		}()
	}
	wg.Wait()
	if succeeded.Load() != 1 {
		t.Fatal("ticket not consumed atomically")
	}
	if s.wsUpgradeReject(req) != WSCloseUnauthorized {
		t.Fatal("ticket replay")
	}
	expired := s.wsTickets.mint(time.Now().Add(-time.Minute), session)
	if s.wsTickets.consume(expired, time.Now()) {
		t.Fatal("expired ticket accepted")
	}
	session.ExpiresAt = 1
	if call("POST", "/api/auth/ws-ticket").Code != 401 {
		t.Fatal("expired session accepted")
	}
}
