package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

func wizardHome(t *testing.T) string {
	t.Helper()
	hh := oneshotHome(t)
	for _, name := range []string{"TELEGRAM_BOT_TOKEN", "DISCORD_BOT_TOKEN", "SLACK_BOT_TOKEN", "WHATSAPP_ENABLED", "TOOL_GATEWAY_USER_TOKEN", "XAI_API_KEY", "HERMES_RUNTIME_DIR", "HERMES_CUA_DRIVER_CMD"} {
		t.Setenv(name, "")
	}
	t.Setenv("PATH", t.TempDir())
	return hh
}

func TestToolWizardOfflineOracle(t *testing.T) {
	wizardHome(t)
	b, err := os.ReadFile("../../testdata/golden/oracle/tools_setup.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Summary string
		Setup   []struct {
			Key, Output string
			Code        int
		} `json:"post_setup"`
	}
	if err = json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	prior := runStdin
	runStdin = strings.NewReader("")
	t.Cleanup(func() { runStdin = prior })
	for _, tc := range data.Setup {
		rc, out, stderr := run("tools", "post-setup", tc.Key)
		if rc != tc.Code || out != tc.Output || stderr != "" {
			t.Errorf("%s: %d %q %q want %d %q", tc.Key, rc, out, stderr, tc.Code, tc.Output)
		}
	}
	var buf bytes.Buffer
	rc := configureTools(&Ctx{Args: argparse.Namespace{"summary": true}, Stdout: &buf, Stderr: &buf}, -1)
	if rc != 0 || buf.String() != data.Summary {
		t.Errorf("summary: %d %q want %q", rc, buf.String(), data.Summary)
	}
}

func TestToolWizardPlatformAndPrivacy(t *testing.T) {
	wizardHome(t)
	if err := os.WriteFile(home.ConfigPath(), []byte("platform_toolsets:\n  cli: []\n  telegram: [file]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TELEGRAM_BOT_TOKEN", "TESTONLY")
	if got := toolPlatforms(); !slices.Equal(got, []string{"cli", "telegram"}) {
		t.Fatal(got)
	}
	var out bytes.Buffer
	c := &Ctx{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out}
	cfg, err := config.LoadForSave(home.ConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	v := toolsets.NewView(cfg)
	idx := 0
	var input string
	for _, r := range v.EffectiveConfigurable() {
		if !toolsets.AllowedForPlatform(r[0], "cli") || slices.Contains(toolsets.Data.ConfigOnly, r[0]) {
			continue
		}
		idx++
		if r[0] == "file" {
			input = fmt.Sprint(idx, "\n\n")
			break
		}
	}
	if input == "" {
		t.Fatal("file toolset missing")
	}
	c.Stdin = strings.NewReader(input)
	if err = toolPlatformMenu(c, -1, cfg, v, []string{"cli"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = config.LoadForSave(home.ConfigPath())
	if err != nil || !v.PlatformTools(cfg, "cli", false)["file"] || !v.PlatformTools(cfg, "telegram", false)["file"] {
		t.Fatalf("platform save: %s %v", out.String(), err)
	}
	c.Stdin = strings.NewReader("n\n")
	if err = toolMetrics(c, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := config.LoadUser(home.ConfigPath())
	if err != nil || toolSetting(raw, "telemetry", "shared_metrics", "enabled") != false || toolSetting(raw, "telemetry", "shared_metrics", "send") != false {
		t.Fatalf("consent: %v %v", raw, err)
	}
}

func TestToolWizardBackendSelection(t *testing.T) {
	wizardHome(t)
	cfg := pyval.NewMap()
	web := toolSection(cfg, "web")
	web.Set("use_gateway", true)
	web.Set("search_backend", "brave-free")
	web.Set("extract_backend", "tavily")
	p := toolProvider{Web: "exa", Tier: "free"}
	p.apply(cfg)
	if !p.active(cfg) || web.M["use_gateway"] != nil || web.M["search_backend"] != "brave-free" {
		t.Fatalf("%+v", web)
	}
	toolProvider{Web: "firecrawl", Managed: "web"}.apply(cfg)
	if web.M["backend"] != "nous" || web.M["search_backend"] != nil || web.M["extract_backend"] != nil {
		t.Fatal(web)
	}
	v := toolSection(toolSection(cfg, "auxiliary"), "vision")
	for _, k := range []string{"api_key", "key_env", "api_key_env", "model", "provider", "base_url", "api_mode"} {
		v.Set(k, "OLD")
	}
	var out bytes.Buffer
	c := &Ctx{Stdin: strings.NewReader("1\n"), Stdout: &out, Stderr: &out}
	if err := chooseToolVision(c, -1, cfg); err != nil || len(v.Keys) > 0 {
		t.Fatalf("old credentials: %v %v", v, err)
	}
	c.Stdin = strings.NewReader("1\n")
	if err := chooseToolProvider(c, -1, "tts", cfg, true); err != nil || toolSetting(cfg, "tts", "provider") != "edge" {
		t.Fatalf("TTS %v %v", cfg, err)
	}
	filters := pyval.NewMap()
	all := []mcp.Tool{{Name: "list"}, {Name: "edit"}, {Name: "private_code"}}
	applyToolChecklist(c, "example", filters, all, []bool{true, false, true}, []string{"private_*", "list", "hidden"}, false)
	if got := toolsets.ParseConfigStringList(filters.M["exclude"]); !slices.Equal(got, []string{"private_*", "edit", "hidden"}) {
		t.Fatal(got)
	}
	applyToolChecklist(c, "example", filters, all, []bool{false, false, false}, nil, true)
	if _, present := filters.M["include"].([]any); !present || filters.M["exclude"] != nil {
		t.Fatal(filters)
	}
}

func TestToolWizardBoundedInstallers(t *testing.T) {
	hh := wizardHome(t)
	bin := os.Getenv("PATH")
	t.Setenv("XAI_API_KEY", "TESTONLY")
	var out bytes.Buffer
	c := &Ctx{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out}
	if err := toolPostSetup(c, "xai_grok", -1); err != nil || !strings.Contains(out.String(), "existing XAI_API_KEY") {
		t.Fatal(out.String())
	}
	target, _ := currentChromiumTarget()
	if target != "" {
		entry := filepath.Join(packageStoreRoot(), chromiumEntryName)
		if err := os.MkdirAll(entry, 0700); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{installationCompleteName, chromeBinaryNames(target)[0]} {
			if err := os.WriteFile(filepath.Join(entry, file), nil, 0700); err != nil {
				t.Fatal(err)
			}
		}
		orig := FetchChromium
		FetchChromium = func(s, d string) error { t.Fatal("unexpected download"); return nil }
		t.Cleanup(func() { FetchChromium = orig })
		if err := toolPostSetup(c, "chromium", -1); err != nil || !strings.Contains(out.String(), "Chromium ready:") {
			t.Fatal(out.String())
		}
	}
	script := `#!/bin/sh
printf '%s\n' "$*" >> "$PWD/calls"
if [ "$2" = venv ]; then
 /bin/mkdir -p "$3/bin"
 printf '#!/bin/sh\nexit 0\n' >"$3/bin/python"
 /bin/chmod +x "$3/bin/python"
fi
`
	if err := os.WriteFile(filepath.Join(bin, "uv"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := toolPostSetup(c, "ddgs", -1); err != nil {
		t.Fatal(err)
	}
	calls, err := os.ReadFile(filepath.Join(hh, "tools", "providers", "calls"))
	if err != nil || !strings.Contains(string(calls), "ddgs==9.16.0") || !strings.Contains(out.String(), "ddgs dependencies ready") {
		t.Fatalf("%v %s %s", err, calls, out.String())
	}
}

func TestToolWizardPTY(t *testing.T) {
	if os.Getenv("TEST_TOOLS_PTY") == "1" {
		if code := Run([]string{"tools"}, os.Stdout, os.Stderr); code != 0 {
			t.Fatal(code)
		}
		return
	}
	hh := wizardHome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p, err := proc.Start(ctx, proc.Cmd{Argv: []string{os.Args[0], "-test.run=^TestToolWizardPTY$"}, PTY: true, Rows: 18, Cols: 96,
		Env: []string{"TEST_TOOLS_PTY=1", "HERMES_HOME=" + hh, "HOME=" + filepath.Join(hh, "uh"), "PATH=/usr/bin:/bin", "TERM=xterm-256color", "NO_COLOR=1"}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.PTY.Close()
	var buf bytes.Buffer
	sent := false
	for {
		b := make([]byte, 4096)
		n, e := p.Stdout.Read(b)
		buf.Write(b[:n])
		if !sent && strings.Contains(buf.String(), "Select an option:") {
			io.WriteString(p.Stdin, "\x1b[A\r")
			sent = true
		}
		if e != nil {
			break
		}
	}
	if code, e := p.Wait(); e != nil || code != 0 || !sent || !strings.Contains(buf.String(), "Tool configuration saved to") {
		t.Fatalf("exit %d %v: %s", code, e, buf.String())
	}
}
