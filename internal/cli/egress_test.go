package cli

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/egress"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// egressFakeBin is the fixed PATH dir the egress goldens were recorded with (the binary path is
// printed and sizes the status table): testdata/egress/{iron-proxy,ip}, TESTONLY stand-ins.
const egressFakeBin = "/tmp/hermes-par10-fakebin"

func installEgressFakeBin(t *testing.T) string {
	t.Helper()
	// Keep the recorded path width without sharing executable files across runs.
	dir := "/tmp/hermes-par" + rand.Text()[:10]
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if len(dir) != len(egressFakeBin) {
		t.Fatalf("fixture path width changed: %s", dir)
	}
	for _, n := range []string{"iron-proxy", "ip"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "egress", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, n), b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Generate a genuine ephemeral 4096-bit key once per suite. Each isolated
	// home still runs the production x509 request and private-file install.
	// Under load repeated macOS LibreSSL generation can exceed the daemon timeout.
	openssl, err := exec.LookPath("openssl")
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "test-only.key")
	if out, err := exec.Command(openssl, "genrsa", "-out", key, "4096").CombinedOutput(); err != nil {
		t.Fatalf("generate fixture CA key: %v %s", err, out)
	}
	t.Setenv("TEST_EGRESS_OPENSSL", openssl)
	t.Setenv("TEST_EGRESS_KEY", key)
	const fixtureSSL = `#!/bin/sh
set -eu
if [ "$1" = genrsa ]; then
    [ "$#" = 4 ] && [ "$2" = -out ] && [ "$4" = 4096 ] || exit 2
    umask 077
    cat "$TEST_EGRESS_KEY" > "$3"
else
    exec "$TEST_EGRESS_OPENSSL" "$@"
fi
`
	if err := os.WriteFile(filepath.Join(dir, "openssl"), []byte(fixtureSSL), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	return dir
}

func TestEgressMatchOfficial(t *testing.T) {
	dir := installEgressFakeBin(t)
	replayOracleHomeSuiteWithSetup(t, "egress.json", func(t *testing.T, tc *oracleHomeCase) {
		t.Cleanup(func() { egress.StopProxy() })
		for i := range tc.Steps {
			st := &tc.Steps[i]
			st.Stdout = strings.ReplaceAll(st.Stdout, egressFakeBin, dir)
			st.Stderr = strings.ReplaceAll(st.Stderr, egressFakeBin, dir)
		}
	})
}

// TestEgressProxyConfigMatchesOfficial compares proxy.yaml / mappings.json bytes and provider
// discovery with official build_proxy_config / write_* / discover_* (scripts/dump_egress_config.py).
func TestEgressProxyConfigMatchesOfficial(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/egress_config.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Mappings [][]any
		KW       struct {
			TunnelPort        int      `json:"tunnel_port"`
			AllowedHosts      []string `json:"allowed_hosts"`
			UpstreamDenyCIDRs []string `json:"upstream_deny_cidrs"`
			HTTPListen        []string `json:"http_listen"`
		} `json:"kw"`
		ProxyYAML    string            `json:"proxy_yaml"`
		MappingsJSON string            `json:"mappings_json"`
		Loaded       [][]any           `json:"loaded"`
		Env          map[string]string `json:"env"`
		Discovered   [][]any           `json:"discovered"`
		Uncovered    []string          `json:"uncovered"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	strs := func(v any) []string {
		var out []string
		for _, x := range v.([]any) {
			out = append(out, x.(string))
		}
		return out
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			t.Setenv("HERMES_HOME", t.TempDir())
			if tc.Name == "discover" {
				d := egress.DiscoverProviderMappings(nil, egress.Env(tc.Env))
				var got [][]any
				for _, m := range d {
					prefix := m.ProxyToken[:strings.LastIndex(m.ProxyToken, "-")]
					got = append(got, []any{m.RealEnvName, m.Hosts, m.MatchHeaders, nzs(m.Aliases), prefix})
				}
				if g, w := normJSON(got), normJSON(tc.Discovered); !jsonEq(g, w) {
					t.Fatalf("discovered\n got %v\nwant %v", g, w)
				}
				if g, w := normJSON(egress.DiscoverUncoveredProviders(nil, egress.Env(tc.Env))), normJSON(tc.Uncovered); !jsonEq(g, w) {
					t.Fatalf("uncovered got %v want %v", g, w)
				}
				return
			}
			var ms []egress.TokenMapping
			for _, m := range tc.Mappings {
				ms = append(ms, egress.TokenMapping{ProxyToken: m[0].(string), RealEnvName: m[1].(string), Hosts: strs(m[2]), MatchHeaders: strs(m[3]), Aliases: strs(m[4])})
			}
			o := egress.ConfigOptions{CACert: "/H/proxy/ca.crt", CAKey: "/H/proxy/ca.key", TunnelPort: tc.KW.TunnelPort,
				AllowedHosts: tc.KW.AllowedHosts, HTTPListen: tc.KW.HTTPListen}
			if tc.KW.UpstreamDenyCIDRs != nil {
				o.DenySet, o.UpstreamDenyCIDRs = true, tc.KW.UpstreamDenyCIDRs
			}
			yp, err := egress.WriteProxyConfig(egress.BuildProxyConfig(ms, o))
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(yp); string(b) != tc.ProxyYAML {
				t.Errorf("proxy.yaml\n got %q\nwant %q", b, tc.ProxyYAML)
			}
			mp, err := egress.WriteMappings(ms)
			if err != nil {
				t.Fatal(err)
			}
			if b, _ := os.ReadFile(mp); string(b) != tc.MappingsJSON {
				t.Errorf("mappings.json\n got %q\nwant %q", b, tc.MappingsJSON)
			}
			for _, p := range []string{yp, mp} {
				if st, _ := os.Stat(p); st.Mode().Perm() != 0o600 {
					t.Errorf("%s mode %v", p, st.Mode().Perm())
				}
			}
			var loaded [][]any
			for _, m := range egress.LoadMappings() {
				loaded = append(loaded, []any{m.ProxyToken, m.RealEnvName, nzs(m.Hosts), nzs(m.MatchHeaders), nzs(m.Aliases)})
			}
			if g, w := normJSON(nzAny(loaded)), normJSON(nzAny(tc.Loaded)); !jsonEq(g, w) {
				t.Errorf("loaded got %v want %v", g, w)
			}
		})
	}
	_ = pyval.NewMap
}

func nzs(xs []string) []string {
	if xs == nil {
		return []string{}
	}
	return xs
}

func jsonEq(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func nzAny(xs [][]any) [][]any {
	if xs == nil {
		return [][]any{}
	}
	return xs
}
