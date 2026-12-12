package codexruntime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestCodexProjectionMatchesOfficial(t *testing.T) {
	data, e := os.ReadFile("../../testdata/golden/codex_runtime.json")
	if e != nil {
		t.Fatal(e)
	}
	var cases []struct {
		Entry   json.RawMessage
		Skipped []string
		Block   string
	}
	if e = json.Unmarshal(data, &cases); e != nil || len(cases) != 5 {
		t.Fatal(e, len(cases))
	}
	for i, c := range cases {
		raw, e := pyval.FromJSON(c.Entry)
		if e != nil {
			t.Fatal(e)
		}
		m, skips := translate(raw.(*pyval.Map))
		if !slices.Equal(skips, c.Skipped) {
			t.Errorf("case %d skips %q want %q", i, skips, c.Skipped)
		}
		servers := map[string]*pyval.Map{}
		if m != nil {
			servers["demo.server"] = m
		}
		got := render(servers, []plugin{{"test@openai-curated", false}}, ":workspace")
		if got != c.Block {
			t.Errorf("case %d got %q want %q", i, got, c.Block)
		}
	}
}

func TestCodexProjectionOwnedAndIdempotent(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", filepath.Join(root, "test-home"))
	t.Setenv("SYNTHETIC_UNRELATED_KEY", "private")
	binary := filepath.Join(root, "fake codex")
	body := `#!/bin/sh
test "$1" = "app-server" || exit 2
test -z "$SYNTHETIC_UNRELATED_KEY" || exit 3
read -r init
echo '{"id":1,"result":{}}'
read -r initialized
read -r list
echo '{"id":2,"result":{"marketplaces":[{"name":"test","plugins":[{"name":"ok","installed":true,"enabled":false},{"name":"ok","installed":true},{"name":"skip","installed":true,"availability":"UNKNOWN"},{"name":"other","installed":false}]}]}}'
`
	if e := os.WriteFile(binary, []byte(body), 0700); e != nil {
		t.Fatal(e)
	}
	cfg := pyval.NewMap()
	model := pyval.NewMap()
	model.Set("codex_bin", binary)
	cfg.Set("model", model)
	servers := pyval.NewMap()
	for _, k := range []string{"owned", "hermes"} {
		server := pyval.NewMap()
		server.Set("command", "test")
		servers.Set(k, server)
	}
	cfg.Set("mcp_servers", servers)
	original := "user = true\n# keep this\n\n[mcp_servers.owned]\ncommand = 'user-tool'\n\n[features]\nfoo = true\n"
	path := filepath.Join(root, "config.toml")
	if e := os.WriteFile(path, []byte(original), 0600); e != nil {
		t.Fatal(e)
	}
	run := func(dry bool) Report { return Migrate(context.Background(), cfg, root, "/fixture/hermes", dry) }
	read := func() string {
		data, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		return string(data)
	}
	if r := run(true); r.Written || read() != original || !slices.Equal(r.Preserved, []string{"owned"}) {
		t.Fatalf("preview %+v", r)
	}
	r := run(false)
	if !r.Written || len(r.Errors) > 0 || r.QueryError != nil || !slices.Equal(r.Plugins, []string{"ok@test"}) {
		t.Fatalf("write %s", r.JSON())
	}
	first := read()
	for _, snippet := range []string{"user = true\n# keep this", "[mcp_servers.owned]\ncommand = 'user-tool'", "[features]\nfoo = true", "[plugins.\"ok@test\"]\nenabled = false", "default_permissions = \":workspace\"", "[mcp_servers.hermes-tools]", StdioArg} {
		if !strings.Contains(first, snippet) {
			t.Errorf("missing %q in %q", snippet, first)
		}
	}
	if r := run(false); !r.Written || read() != first {
		t.Fatalf("not idempotent %s\n%s\n%s", r.JSON(), first, read())
	}
	if e := os.WriteFile(path, []byte("bad = ["), 0600); e != nil {
		t.Fatal(e)
	}
	if r := run(false); r.Written || len(r.Errors) == 0 || read() != "bad = [" {
		t.Fatalf("invalid TOML %+v", r)
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if r := run(false); !r.Written {
		t.Fatalf("first publication %s", r.JSON())
	}
}

func TestCodexToolsStdio(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", root)
	var out, stderr bytes.Buffer
	req := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/list"}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"terminal","arguments":{}}}
{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"skills_list","arguments":{}}}
`)
	if code := Serve(req, &out, &stderr); code != 0 || stderr.Len() > 0 {
		t.Fatal(code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatal(len(lines))
	}
	if !strings.Contains(lines[0], "2025-03-26") || !strings.Contains(lines[1], `"name":"skills_list"`) || strings.Contains(lines[1], `"name":"terminal"`) || !strings.Contains(lines[2], "Unknown tool") || !strings.Contains(lines[3], "content") {
		t.Fatalf("%q %q %q", lines[0], lines[2], lines[3])
	}
}
