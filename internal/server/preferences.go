package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type preferenceState struct {
	Exists     bool              `json:"exists"`
	Revision   int64             `json:"revision"`
	Generation *string           `json:"generation,omitempty"`
	Values     map[string]string `json:"values"`
}

type preferencePatch struct {
	Changes map[string]*string `json:"values"`
	Seed    bool               `json:"seed"`
}

func preferencePath() string {
	dir, _ := filepath.Abs(home.Dir())
	if strings.EqualFold(filepath.Base(filepath.Dir(dir)), "profiles") {
		dir = filepath.Dir(filepath.Dir(dir))
	}
	return filepath.Join(dir, "ui-preferences.json")
}

func readPreferences(path string) (preferenceState, []byte, error) {
	out := preferenceState{Values: map[string]string{}}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return out, nil, nil
	}
	if err != nil {
		return out, nil, err
	}
	if !info.Mode().IsRegular() {
		return out, nil, errors.New("preferences store is unreadable")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out, nil, err
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &raw) != nil || raw == nil {
		return out, data, nil
	}
	out.Exists = true
	var generation string
	_ = json.Unmarshal(raw["generation"], &generation)
	out.Generation = &generation
	_ = json.Unmarshal(raw["revision"], &out.Revision)
	var values map[string]any
	_ = json.Unmarshal(raw["values"], &values)
	for k, v := range values {
		if val, ok := v.(string); ok {
			out.Values[k] = val
		}
	}
	return out, nil, nil
}

func preferenceNonce() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// Serialize stale-lock recovery on the old inode. Multiple writers may
// discover the same expired lock before the first one replaces it.
func reapPreferenceLock(path string, observed os.FileInfo) {
	dir, err := os.Open(path)
	if err != nil {
		return
	}
	defer dir.Close()
	if syscall.Flock(int(dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(observed, current) || time.Since(current.ModTime()) <= 10*time.Second {
		return
	}
	stale := path + ".stale-" + preferenceNonce()
	if os.Rename(path, stale) == nil {
		_ = os.Remove(filepath.Join(stale, "owner"))
		_ = os.Remove(stale)
	}
}

// Use the same owner file as Electron. A holder that lost the directory
// cannot commit or remove the new holder's lock.
func lockPreferences(ctx context.Context, path string) (func() bool, func(), error) {
	lock := path + ".lock"
	owner := filepath.Join(lock, "owner")
	deadline := time.Now().Add(3 * time.Second)
	for {
		if err := os.Mkdir(lock, 0700); err == nil {
			break
		} else if !os.IsExist(err) {
			return nil, nil, err
		}
		st, err := os.Lstat(lock)
		if err == nil && st.IsDir() && time.Since(st.ModTime()) > 10*time.Second {
			reapPreferenceLock(lock, st)
		}
		if time.Now().After(deadline) {
			return nil, nil, errors.New("preferences store is busy")
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	token := []byte(fmt.Sprintf("%d-%s", os.Getpid(), preferenceNonce()))
	if err := os.WriteFile(owner, token, 0600); err != nil {
		_ = os.Remove(lock)
		return nil, nil, err
	}
	owns := func() bool {
		v, err := os.ReadFile(owner)
		return err == nil && bytes.Equal(v, token)
	}
	return owns, func() {
		if owns() {
			_ = os.Remove(owner)
			_ = os.Remove(lock)
		}
	}, nil
}

func savePreferences(ctx context.Context, path string, p preferencePatch) (preferenceState, int, error) {
	var empty preferenceState
	for k, v := range p.Changes {
		if utf8.RuneCountInString(k) > 256 || !(strings.HasPrefix(k, "hermes.desktop.") || strings.HasPrefix(k, "hermes-desktop-") || strings.HasPrefix(k, "hermes-onboarding-")) {
			return empty, 400, fmt.Errorf("unsupported preference key: '%s'", strings.ReplaceAll(k, "'", "\\'"))
		}
		if v != nil && utf8.RuneCountInString(*v) > 256*1024 {
			return empty, 400, fmt.Errorf("unsupported value for %s", k)
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return empty, 503, err
	}
	owns, release, err := lockPreferences(ctx, path)
	if err != nil {
		return empty, 503, err
	}
	defer release()
	state, corrupt, err := readPreferences(path)
	if err != nil {
		return empty, 503, err
	}
	merged := maps.Clone(state.Values)
	for k, v := range p.Changes {
		_, exists := merged[k]
		if p.Seed && (exists || v == nil) {
			continue
		}
		if v == nil {
			delete(merged, k)
		} else {
			merged[k] = *v
		}
	}
	size := 0
	for k, v := range merged {
		size += utf8.RuneCountInString(k) + utf8.RuneCountInString(v)
	}
	if len(merged) > 512 || size > 2*1024*1024 {
		return empty, 400, errors.New("preferences store is full")
	}
	if maps.Equal(merged, state.Values) {
		return state, 200, nil
	}
	if state.Generation == nil || *state.Generation == "" {
		nonce := preferenceNonce()
		state.Generation = &nonce
	}
	state.Exists, state.Revision, state.Values = true, state.Revision+1, merged
	tmp, err := os.CreateTemp(dir, ".ui-preferences-*")
	if err != nil {
		return empty, 503, err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(map[string]any{"version": 1, "generation": *state.Generation, "revision": state.Revision, "values": merged})
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return empty, 503, err
	}
	if !owns() {
		return empty, 503, errors.New("preferences store lock was taken over")
	}
	if corrupt != nil {
		backup := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixMilli())
		if err := os.Link(path, backup); err != nil {
			return empty, 503, err
		}
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return empty, 503, err
	}
	return state, 200, nil
}

func (s *Server) handlePreferences(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	path := preferencePath()
	var state preferenceState
	var err error
	code := 200
	switch r.Method {
	case http.MethodGet:
		state, _, err = readPreferences(path)
		if err != nil {
			code = 503
		}
	case http.MethodPatch:
		var patch *preferencePatch
		err = json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&patch)
		if err != nil || patch == nil {
			writeJSON(w, 422, map[string]any{"detail": "Invalid preference patch"})
			return
		}
		state, code, err = savePreferences(r.Context(), path, *patch)
	default:
		w.Header().Set("Allow", "GET, PATCH")
		http.Error(w, "method not allowed", 405)
		return
	}
	if err != nil {
		writeJSON(w, code, map[string]string{"detail": err.Error()})
		return
	}
	writeJSON(w, code, state)
}
