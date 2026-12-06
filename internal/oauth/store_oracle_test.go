package oauth

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type storeCase struct {
	Name    string            `json:"name"`
	Profile *string           `json:"profile"`
	Files   map[string]string `json:"files"`
	Ops     []json.RawMessage `json:"ops"`
	Steps   []json.RawMessage `json:"steps"`
	Final   map[string]struct {
		Text string `json:"text"`
		Mode string `json:"mode"`
	} `json:"final_files"`
}

func pv(t *testing.T, raw []byte) any {
	t.Helper()
	v, err := pyval.FromJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func strList(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, x := range l {
		out = append(out, x.(string))
	}
	return out
}

var tsRE = regexp.MustCompile(`"updated_at": "[^"]*"`)

// TestStoreMatchesOfficial replays testdata/golden/oracle/oauth_store.json, recorded from the
// official hermes_cli.auth persistence layer by scripts/oracle_oauth_store.py: every op's return
// value and the final bytes and modes of auth.json, auth.lock and auth.json.corrupt.
func TestStoreMatchesOfficial(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	b, err := os.ReadFile("../../testdata/golden/oracle/oauth_store.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []storeCase
	if err := json.Unmarshal(b, &cases); err != nil || len(cases) < 15 {
		t.Fatal(err, len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			h := t.TempDir()
			root := filepath.Join(h, ".hermes")
			hh := root
			if c.Profile != nil {
				hh = filepath.Join(root, "profiles", *c.Profile)
			}
			if err := os.MkdirAll(hh, 0o755); err != nil {
				t.Fatal(err)
			}
			for rel, text := range c.Files {
				p := filepath.Join(h, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s := StoreAt(hh, root)
			for i, rawOp := range c.Ops {
				op := pv(t, rawOp).(*pyval.Map)
				got, err := runStoreOp(s, op, h)
				var want map[string]json.RawMessage
				json.Unmarshal(c.Steps[i], &want)
				if e, ok := want["error"]; ok {
					if err == nil {
						t.Fatalf("op %d: want error %s", i, e)
					}
					continue
				}
				if err != nil {
					t.Fatalf("op %d %s: %v", i, rawOp, err)
				}
				if m, ok := got.(*pyval.Map); ok {
					if _, has := m.Get("updated_at"); has {
						m.Set("updated_at", "<TS>")
					}
				}
				if g, w := pyval.JSONDumps(got), pyval.JSONDumps(pv(t, want["result"])); g != w {
					t.Fatalf("op %d %s:\n got %s\nwant %s", i, rawOp, g, w)
				}
			}
			files := map[string][2]string{}
			filepath.Walk(h, func(p string, info os.FileInfo, err error) error {
				if err != nil || info.IsDir() || !(strings.HasPrefix(info.Name(), "auth") || strings.HasPrefix(info.Name(), ".auth")) {
					return nil
				}
				rel, _ := filepath.Rel(h, p)
				raw, _ := os.ReadFile(p)
				files[rel] = [2]string{tsRE.ReplaceAllString(string(raw), `"updated_at": "<TS>"`), fmt.Sprintf("0o%o", info.Mode().Perm())}
				return nil
			})
			var gotNames, wantNames []string
			for k := range files {
				gotNames = append(gotNames, k)
			}
			for k := range c.Final {
				wantNames = append(wantNames, k)
			}
			sort.Strings(gotNames)
			sort.Strings(wantNames)
			if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
				t.Fatalf("files %v want %v", gotNames, wantNames)
			}
			for k, w := range c.Final {
				if files[k][0] != w.Text || files[k][1] != w.Mode {
					t.Fatalf("%s:\n got %s %q\nwant %s %q", k, files[k][1], files[k][0], w.Mode, w.Text)
				}
			}
		})
	}
}

func runStoreOp(s *Store, op *pyval.Map, homeDir string) (any, error) {
	p := strOf(op.M["provider"])
	switch strOf(op.M["op"]) {
	case "load":
		return s.Load()
	case "save_active_provider_state":
		return nil, s.SaveActiveProviderState(p, op.M["state"].(*pyval.Map))
	case "mark_active_if_unset":
		return nil, s.MarkProviderActiveIfUnset(p)
	case "provider_state":
		st, err := s.ProviderState(p)
		if st == nil {
			return nil, err
		}
		return st, err
	case "read_pool":
		if p == "" {
			return s.ReadCredentialPool()
		}
		return s.ReadCredentialPoolFor(p)
	case "write_pool":
		opt := WritePoolOptions{RemovedIDs: strList(op.M["removed_ids"]), StatusClearedIDs: strList(op.M["status_cleared_ids"])}
		if tb, ok := op.M["token_bases"].(*pyval.Map); ok {
			opt.TokenBases = map[string]TokenPair{}
			for _, k := range tb.Keys {
				l := tb.M[k].([]any)
				opt.TokenBases[k] = TokenPair{l[0], l[1]}
			}
		}
		return s.WriteCredentialPool(p, op.M["entries"].([]any), opt)
	case "suppress":
		return nil, s.SuppressCredentialSource(p, strOf(op.M["source"]))
	case "unsuppress":
		return s.UnsuppressCredentialSource(p, strOf(op.M["source"]))
	case "is_suppressed":
		return s.IsSourceSuppressed(p, strOf(op.M["source"])), nil
	case "suppressed":
		out := []any{}
		for _, x := range s.SuppressedCredentialSources(p) {
			out = append(out, x)
		}
		return out, nil
	case "clear":
		return s.ClearProviderAuth(p)
	case "deactivate":
		return nil, s.DeactivateProvider()
	case "refresh_write":
		var res *pyval.Map
		err := s.ProviderTx(p, LockTimeout, func(store, state *pyval.Map, source string) error {
			res = pyval.NewMap()
			if state == nil {
				res.Set("read", nil)
			} else {
				res.Set("read", copyMap(state))
			}
			newState := pyval.NewMap()
			if state != nil {
				newState = copyMap(state)
			}
			upd := op.M["update"].(*pyval.Map)
			for _, k := range upd.Keys {
				newState.Set(k, upd.M[k])
			}
			if source == "" {
				res.Set("source", nil)
			} else {
				rel, _ := filepath.Rel(homeDir, source)
				res.Set("source", rel)
			}
			return s.SaveProviderStateToSource(store, p, newState, source)
		})
		return res, err
	}
	return nil, fmt.Errorf("unknown op %v", op.M["op"])
}

func TestLockTimeoutNamesLiveHolder(t *testing.T) {
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth.json")
	unlock, err := LockFile(auth, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(LockPath(auth))
	if strings.TrimSpace(string(raw)) != fmt.Sprint(os.Getpid()) {
		t.Fatalf("pid stamp %q", raw)
	}
	t0 := time.Now()
	_, err = LockFile(auth, 0)
	if err == nil || time.Since(t0) < 900*time.Millisecond {
		t.Fatalf("expected ~1s timeout, got %v after %v", err, time.Since(t0))
	}
	// Own pid is filtered from the hint (official: pid == os.getpid() → no blame).
	if want := fmt.Sprintf("Timed out waiting for auth store lock (%s)", LockPath(auth)); err.Error() != want {
		t.Fatalf("%q", err)
	}
	unlock()
	if raw, _ := os.ReadFile(LockPath(auth)); len(raw) != 0 {
		t.Fatalf("stamp not cleared: %q", raw)
	}
	os.WriteFile(LockPath(auth), []byte("1\n"), 0o644)
	if h := lockHolderHint(LockPath(auth)); h != "another hermes process (pid 1) probably still holds it" {
		t.Fatal(h)
	}
}

func TestUnreadableStoreIsAnErrorNotEmpty(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads 0000 files")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "auth.json")
	os.WriteFile(p, []byte(`{"providers": {"x": {}}}`), 0o000)
	s := &Store{Path: p}
	if _, err := s.Load(); err == nil {
		t.Fatal("unreadable store must not degrade to empty")
	}
	if err := s.MarkProviderActiveIfUnset("x"); err == nil {
		t.Fatal("write over unreadable store")
	}
}

func TestPyFromISOFormatAndTimestamps(t *testing.T) {
	for in, want := range map[string]string{
		"2030-01-01":                   "2030-01-01T00:00:00",
		"2030-01-01 00:00:00.5Z":       "2030-01-01T00:00:00.5Z",
		"2030-01-01T00:00:00+0900":     "2029-12-31T15:00:00Z",
		"2030-01-01T00:00:00+09":       "2029-12-31T15:00:00Z",
		"20300101T000000Z":             "2030-01-01T00:00:00Z",
		"2030-01-01T24:00Z":            "2030-01-02T00:00:00Z",
		"2030-01-01T00:00:00.1234567Z": "2030-01-01T00:00:00.123456Z",
	} {
		got, ok := PyFromISOFormat(in)
		if !ok {
			t.Fatalf("%s rejected", in)
		}
		if strings.HasSuffix(want, "Z") {
			if g := got.UTC().Format("2006-01-02T15:04:05.999999Z"); g != want {
				t.Errorf("%s: %s want %s", in, g, want)
			}
		}
	}
	for _, bad := range []string{"2030-02-30", "x", "2030-01-01T25:00", "2030-01-01T24:01"} {
		if _, ok := PyFromISOFormat(bad); ok {
			t.Errorf("%s accepted", bad)
		}
	}
	for v, want := range map[any]float64{int64(1700000000000): 1700000000, "1700000000": 1700000000, 2.5: 2.5} {
		if got, ok := ParseAbsoluteTimestamp(v); !ok || got != want {
			t.Errorf("%v: %v", v, got)
		}
	}
	for _, v := range []any{nil, "", int64(0), -1.0, "junk"} {
		if _, ok := ParseAbsoluteTimestamp(v); ok {
			t.Errorf("%v accepted", v)
		}
	}
	if PyISOFormatUTC(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)) != "2026-01-02T03:04:05+00:00" ||
		PyISOFormatUTC(time.Date(2026, 1, 2, 3, 4, 5, 1500, time.UTC)) != "2026-01-02T03:04:05.000001+00:00" {
		t.Fatal("isoformat")
	}
}
