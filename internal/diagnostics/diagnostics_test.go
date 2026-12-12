package diagnostics

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func fixtureHome(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", filepath.Join(h, "user"))
	t.Setenv("HERMES_HOME", h)
	if e := os.MkdirAll(filepath.Join(h, "logs"), 0700); e != nil {
		t.Fatal(e)
	}
	return h
}
func TestDebugSummaryMatchesOfficial(t *testing.T) {
	h := fixtureHome(t)
	data, e := os.ReadFile("../../testdata/golden/diagnostics.json")
	if e != nil {
		t.Fatal(e)
	}
	var doc struct {
		Config         json.RawMessage
		Shape, Section []string
		Toolsets, Log  string
	}
	if e = json.Unmarshal(data, &doc); e != nil {
		t.Fatal(e)
	}
	raw, e := pyval.FromJSON(doc.Config)
	if e != nil {
		t.Fatal(e)
	}
	cfg := raw.(*pyval.Map)
	if got := configShape(cfg, config.Defaults(), 0); !reflect.DeepEqual(got, doc.Shape) {
		t.Errorf("keys %q wanted %q", got, doc.Shape)
	}
	if got := toolsetNames(cfg); got != doc.Toolsets {
		t.Errorf("toolsets %q wanted %q", got, doc.Toolsets)
	}
	if e = os.WriteFile(filepath.Join(h, "logs", "agent.log"), []byte(doc.Log), 0600); e != nil {
		t.Fatal(e)
	}
	if got := logSection(200); !reflect.DeepEqual(got, doc.Section) {
		t.Errorf("section %q wanted %q", got, doc.Section)
	}
}
func TestDebugBoundedSnapshot(t *testing.T) {
	h := fixtureHome(t)
	t.Setenv("HERMES_REDACT_SECRETS", "0")
	t.Setenv("SAMPLE_API_KEY", "TESTONLY_OPAQUE")
	p := filepath.Join(h, "logs", "agent.log")
	body := "old\n" + strings.Repeat("line\n", 110000) + "tail TESTONLY_OPAQUE admin@example.invalid\n"
	if e := os.WriteFile(p+".1", []byte(body), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(p+".1", filepath.Join(h, "logs", "gateway.log")); e != nil {
		t.Fatal(e)
	}
	snap := captureLog("agent", 1, scrubber(true))
	if !snap.present || !strings.HasPrefix(snap.full, "[... truncated") || strings.Contains(snap.full, "TESTONLY") || strings.Contains(snap.tail, "line\n") || !strings.Contains(snap.tail, "[REDACTED_EMAIL]") || len(snap.full) > maxLogBytes+100 {
		t.Fatalf("tail %q length %d", snap.tail, len(snap.full))
	}
	if captureLog("gateway", 10, scrubber(false)).present {
		t.Fatal("symlink followed")
	}
	if e := os.WriteFile(p, []byte(strings.Repeat("a", 32)+"\nββββββ\nok"), 0600); e != nil {
		t.Fatal(e)
	}
	f, e := os.Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	st, _ := f.Stat()
	got, e := readLog(f, st.Size(), 7, 1, scrubber(false))
	if e != nil || !strings.HasSuffix(got.full, "\nok") || strings.Contains(got.full, "β") {
		t.Fatalf("partial line escaped: %v %q", e, got.full)
	}
}

type localTransport func(r *http.Request) (*http.Response, error)

func (m localTransport) RoundTrip(r *http.Request) (*http.Response, error) { return m(r) }
func TestDebugDeleteSweepConcurrentUpdate(t *testing.T) {
	fixtureHome(t)
	now := time.Unix(1800000000, 0)
	c := Client{Now: func() time.Time { return now }}
	const old = "https://paste.rs/old"
	if e := c.schedule(old); e != nil {
		t.Fatal(e)
	}
	now = now.Add(7 * time.Hour)
	c.Transport = localTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "DELETE" || r.URL.String() != old {
			t.Fatal("wrong delete")
		}
		if e := c.schedule(old); e != nil {
			t.Fatal(e)
		}
		if e := c.schedule("https://paste.rs/new"); e != nil {
			t.Fatal(e)
		}
		return &http.Response{StatusCode: 204, Body: io.NopCloser(bytes.NewReader(nil))}, nil
	})
	c.Sweep()
	entries, e := loadPending(pendingPath())
	if e != nil || len(entries) != 2 || entries[0].expiry <= float64(now.Unix()) {
		t.Fatalf("rescheduled update lost: %v %v", entries, e)
	}
	if st, e := os.Stat(pendingPath()); e != nil || st.Mode().Perm() != 0600 {
		t.Fatal("pending metadata not private")
	}
}
