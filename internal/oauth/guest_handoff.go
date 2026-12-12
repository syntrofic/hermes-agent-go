package oauth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func handoffString(row *pyval.Map, k string) string {
	if row == nil || row.M[k] == nil {
		return ""
	}
	return pyval.Str(row.M[k])
}

// GuestHandoffPath resolves the shared, private transfer journal.
func GuestHandoffPath() string {
	dir := strings.TrimSpace(os.Getenv("HERMES_SHARED_AUTH_DIR"))
	if dir == "" {
		dir = filepath.Join(home.DefaultRoot(), "shared")
	}
	if strings.HasPrefix(dir, "~/") {
		if root, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(root, dir[2:])
		}
	}
	return filepath.Join(dir, "guest_handoff.json")
}

// GuestHandoffProfile normalizes profile identity for the shared journal.
func GuestHandoffProfile(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func guestHandoffTime() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000+00:00") }

func readGuestHandoffs(path string) (*pyval.Map, error) {
	if st, err := os.Lstat(path); err == nil && (!st.Mode().IsRegular() || st.Size() > 1<<23) {
		return nil, errors.New("Invalid guest handoff file.")
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		doc := pyval.NewMap()
		doc.Set("_schema", int64(1))
		doc.Set("records", pyval.NewMap())
		return doc, nil
	}
	if err != nil {
		return nil, err
	}
	parsed, err := pyval.FromJSON(bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf}))
	doc, _ := parsed.(*pyval.Map)
	if err != nil || doc == nil {
		return nil, errors.New("Invalid guest handoff file.")
	}
	if _, ok := doc.M["records"].(*pyval.Map); !ok {
		return nil, errors.New("Invalid guest handoff records.")
	}
	return doc, nil
}

// A record is reserved and completed in separate transactions. Neither a
// provider request nor a credential refresh runs while holding this lock.
func updateGuestHandoff(key string, edit func(*pyval.Map) *pyval.Map) (*pyval.Map, error) {
	path := GuestHandoffPath()
	unlock, err := FileLock(LockPath(path), 15*time.Second, "Timed out waiting for guest_handoff.json")
	if err != nil {
		return nil, err
	}
	defer unlock()
	doc, err := readGuestHandoffs(path)
	if err != nil {
		return nil, err
	}
	records := doc.M["records"].(*pyval.Map)
	old, _ := records.M[key].(*pyval.Map)
	row := edit(old)
	if row == nil {
		return nil, nil
	}
	row.Set("updated_at", guestHandoffTime())
	records.Set(key, row)
	return row, SavePrivateJSON(path, doc)
}

// Stage the old free-tier grant before overwriting auth.json. An interrupted
// sign-in is recoverable and a settled record never reopens.
func NoteGuestReplacement(root string, previous *pyval.Map) error {
	token := handoffString(previous, "anon_token")
	if handoffString(previous, "auth_method") != "anonymous" || token == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	key := hex.EncodeToString(hash[:16])
	profile := GuestHandoffProfile(root)
	_, err := updateGuestHandoff(key, func(row *pyval.Map) *pyval.Map {
		if row == nil {
			row = pyval.NewMap()
			row.Set("anon_token", token)
			row.Set("state", "pending")
			row.Set("attempts", int64(0))
			row.Set("created_at", guestHandoffTime())
		}
		profiles, _ := row.M["profiles"].([]any)
		if !slices.Contains(profiles, any(profile)) {
			row.Set("profiles", append(profiles, profile))
		}
		return row
	})
	return err
}

func guestHandoffDue(row *pyval.Map, profile string) bool {
	if row == nil || (row.M["state"] != "pending" && row.M["state"] != "retrying") {
		return false
	}
	profiles, _ := row.M["profiles"].([]any)
	next, _ := strconv.ParseFloat(handoffString(row, "next_attempt_at"), 64)
	return slices.Contains(profiles, any(profile)) && next <= float64(time.Now().UnixNano())/1e9
}

func claimGuest(ctx context.Context, client *http.Client, portal, token, bearer string) (int, *pyval.Map, int) {
	payload, _ := json.Marshal(map[string]string{"token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, portal+"/api/anonymous/claim", bytes.NewReader(payload))
	if err != nil {
		return 0, nil, 0
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+bearer)
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, 0
	}
	defer resp.Body.Close()
	wait, _ := strconv.Atoi(resp.Header.Get("Retry-After"))
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	v, _ := pyval.FromJSON(b)
	data, _ := v.(*pyval.Map)
	return resp.StatusCode, data, wait
}

func finishGuestHandoff(row *pyval.Map, attempt, status int, data *pyval.Map, wait int) *pyval.Map {
	if row == nil || (row.M["state"] != "pending" && row.M["state"] != "retrying") {
		return nil
	}
	failure := handoffString(data, "error")
	row.Set("error", nil)
	row.Set("next_attempt_at", nil)
	retry := []int{60, 600, 3600, 21600}
	switch {
	case status == 200 && handoffString(data, "status") == "claimed":
		row.Set("state", "claimed")
		row.Delete("anon_token")
		connectors, _ := data.M["connectors"].(*pyval.Map)
		kind := handoffString(connectors, "kind")
		if kind == "" {
			kind = "unknown"
		}
		result := pyval.NewMap()
		result.Set("account_email", data.M["account_email"])
		result.Set("destination_org_id", data.M["destination_org_id"])
		result.Set("connectors_kind", kind)
		for _, key := range []string{"moved_toolkits", "dropped_toolkits"} {
			var values []any
			if connectors != nil {
				values, _ = connectors.M[key].([]any)
			}
			result.Set(key, values)
		}
		result.Set("cohort_carried", data.M["cohort_carried"] == true)
		row.Set("result", result)
	case status != 200 && (failure == "unknown_token" || failure == "already_retired"):
		row.Set("state", "gone")
		row.Set("error", failure)
		row.Set("probably_moved", attempt > 1 || failure == "already_retired")
		row.Delete("anon_token")
	case status != 200 && (failure == "client_not_allowed" || failure == "account_locked" || failure == "invalid_request"):
		row.Set("state", "failed")
		row.Set("error", failure)
	case attempt > len(retry):
		row.Set("state", "failed")
	default:
		if wait <= 0 {
			wait = retry[attempt-1]
		}
		row.Set("state", "retrying")
		if status == 0 {
			row.Set("error", "unreachable")
		}
		row.Set("next_attempt_at", float64(time.Now().UnixNano())/1e9+float64(wait))
	}
	return row
}

// The destination is the trusted account portal, never an inference URL
// or user-supplied redirect. Only this profile's own pending claims run.
func DrainGuestHandoffs(ctx context.Context, root, authNousPortal string, transport http.RoundTripper, state *pyval.Map) ([]*pyval.Map, error) {
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	token := handoffString(state, "access_token")
	if token == "" || handoffString(state, "auth_method") == "anonymous" {
		return nil, nil
	}
	if portal := strings.TrimRight(handoffString(state, "portal_base_url"), "/"); portal != "" && portal != authNousPortal {
		return nil, nil
	}
	doc, err := readGuestHandoffs(GuestHandoffPath())
	if err != nil {
		return nil, err
	}
	records := doc.M["records"].(*pyval.Map)
	profile := GuestHandoffProfile(root)
	var completed []*pyval.Map
	for _, key := range records.Keys {
		if ctx.Err() != nil {
			return completed, ctx.Err()
		}
		old, _ := records.M[key].(*pyval.Map)
		if !guestHandoffDue(old, profile) {
			continue
		}
		var attempt int
		row, err := updateGuestHandoff(key, func(r *pyval.Map) *pyval.Map {
			if !guestHandoffDue(r, profile) || handoffString(r, "anon_token") == "" {
				return nil
			}
			n, _ := strconv.Atoi(handoffString(r, "attempts"))
			attempt = max(1, n+1)
			r.Set("attempts", int64(attempt))
			r.Set("last_attempt_at", guestHandoffTime())
			r.Set("next_attempt_at", float64(time.Now().UnixNano())/1e9+30)
			return r
		})
		if err != nil {
			return completed, err
		}
		if row == nil {
			continue
		}
		guest := handoffString(row, "anon_token")
		status, data, wait := claimGuest(ctx, client, authNousPortal, guest, token)
		// Avoid persisting a token echoed by an erroring provider as public metadata.
		if data != nil {
			raw := pyval.JSONDumps(data)
			for _, secret := range []string{token, guest, handoffString(state, "refresh_token")} {
				if len(secret) >= 6 && strings.Contains(raw, secret) {
					status, data = 0, nil
					break
				}
			}
		}
		final, err := updateGuestHandoff(key, func(r *pyval.Map) *pyval.Map { return finishGuestHandoff(r, attempt, status, data, wait) })
		if err != nil {
			return completed, err
		}
		if final != nil {
			completed = append(completed, final)
		}
	}
	return completed, nil
}
