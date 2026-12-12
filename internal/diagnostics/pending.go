package diagnostics

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type pending struct {
	address string
	expiry  float64
}

func pendingPath() string { return filepath.Join(home.Dir(), "pastes", "pending.json") }

func loadPending(path string) ([]pending, error) {
	st, e := os.Lstat(path)
	if os.IsNotExist(e) {
		return nil, nil
	}
	if e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		return nil, errors.New("invalid pending file")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		return nil, e
	}
	var rows []map[string]any
	if e = json.Unmarshal([]byte(strings.TrimPrefix(string(raw), "\ufeff")), &rows); e != nil {
		return nil, e
	}
	out := []pending{}
	for _, row := range rows {
		address, _ := row["url"].(string)
		expiry, ok := row["expire_at"].(float64)
		if !ok {
			if s, ok := row["expire_at"].(string); ok {
				expiry, _ = strconv.ParseFloat(s, 64)
			}
		}
		if pasteID(address) != "" && expiry > 0 {
			out = append(out, pending{address, expiry})
		}
	}
	return out, nil
}

func updatePending(fn func([]pending) []pending) error {
	path := pendingPath()
	parent := filepath.Dir(path)
	if e := os.MkdirAll(parent, 0700); e != nil {
		return e
	}
	if st, e := os.Lstat(parent); e != nil || !st.IsDir() {
		return errors.New("invalid pastes directory")
	}
	lock := path + ".lock"
	if st, e := os.Lstat(lock); e == nil && !st.Mode().IsRegular() {
		return errors.New("invalid pending lock")
	}
	unlock, e := oauth.FileLock(lock, 10*time.Second, "pending paste lock timeout")
	if e != nil {
		return e
	}
	defer unlock()
	rows, e := loadPending(path)
	if e != nil {
		return e
	}
	updated := fn(rows)
	doc := make([]any, 0, len(updated))
	for _, p := range updated {
		row := pyval.NewMap()
		row.Set("url", p.address)
		row.Set("expire_at", p.expiry)
		doc = append(doc, row)
	}
	return oauth.SavePrivateJSON(path, doc)
}

func (c Client) schedule(address string) error {
	expiry := float64(c.now().Add(6*time.Hour).UnixNano()) / 1e9
	return updatePending(func(rows []pending) []pending {
		res := make([]pending, 0, len(rows)+1)
		seen := map[string]int{}
		for _, row := range append(rows, pending{address, expiry}) {
			if i, ok := seen[row.address]; ok {
				res[i].expiry = max(res[i].expiry, row.expiry)
				continue
			}
			seen[row.address] = len(res)
			res = append(res, row)
		}
		return res
	})
}

// Sweep never holds the file lock while waiting on a service. Re-read
// before persisting the result to preserve concurrent upload schedules.
func (c Client) Sweep() {
	path := pendingPath()
	if st, e := os.Lstat(filepath.Dir(path)); e != nil || !st.IsDir() {
		return
	}
	rows, e := loadPending(path)
	if e != nil || len(rows) == 0 {
		return
	}
	now := float64(c.now().UnixNano()) / 1e9
	reaped := map[string]bool{}
	for _, p := range rows {
		if p.expiry <= now && (c.Delete(p.address) == nil || p.expiry+86400 <= now) {
			reaped[p.address] = true
		}
	}
	if len(reaped) == 0 {
		return
	}
	_ = updatePending(func(latest []pending) []pending {
		out := latest[:0]
		for _, p := range latest {
			if !reaped[p.address] || p.expiry > now {
				out = append(out, p)
			}
		}
		return out
	})
}
