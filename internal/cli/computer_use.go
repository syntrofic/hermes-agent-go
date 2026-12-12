package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

func init() {
	for _, path := range []string{"computer-use", "computer-use doctor", "computer-use status", "computer-use install", "computer-use permissions", "computer-use permissions status", "computer-use permissions grant"} {
		Register(path, cmdComputerUse)
	}
}

func cuaJSON(w io.Writer, v any) {
	b, _ := json.MarshalIndent(v, "", "  ")
	fmt.Fprintln(w, asciiEscape(strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(b))))
}

func cmdComputerUse(c *Ctx) int {
	action := strArg(c, "computer_use_action")
	if action == "" {
		return platformHelp(c, 0, "computer-use")
	}
	if action == "install" {
		return cmdCUAInstall(c)
	}
	sub := strArg(c, "computer_use_perms_action")
	if action == "permissions" && sub == "" {
		return platformHelp(c, 0, "computer-use", "permissions")
	}
	cfg, _ := config.LoadUser(home.ConfigPath())
	backend := setupValue(cfg, "computer_use.backend", "cua")
	issue := ""
	if backend != "cua" && backend != "" {
		issue = fmt.Sprintf("computer_use.backend is '%s', but that computer-use provider is not installed (available: cua). Install it under ~/.hermes/plugins/<name>/ or pick a backend with `hermes tools`.", peerDisplay(backend))
		if action != "permissions" || !boolArg(c, "json") {
			fmt.Fprintln(c.Stdout, "Computer Use: "+issue)
			return 2
		}
	}
	path := resolveCUA()
	if issue != "" {
		path = ""
	}
	switch action {
	case "status":
		if path == "" {
			fmt.Fprintln(c.Stdout, "cua-driver: not installed\n  Run: hermes computer-use install")
			return 1
		}
		version, reason := cuaContract(path)
		custom := strings.TrimSpace(os.Getenv("HERMES_CUA_DRIVER_CMD")) != ""
		origin, source := "", "Hermes PM pin"
		if custom {
			origin, source = " [custom binary from HERMES_CUA_DRIVER_CMD]", "externally managed"
		}
		if version != "" {
			version = " (" + peerDisplay(version) + ")"
		}
		fmt.Fprintf(c.Stdout, "cua-driver: installed at %s%s%s\n", peerDisplay(path), origin, version)
		if reason != "" {
			fmt.Fprintln(c.Stdout, "  ⚠ Repair required: "+reason)
			if custom {
				fmt.Fprintln(c.Stdout, "    Update the binary selected by HERMES_CUA_DRIVER_CMD, or unset the override and run: hermes computer-use install --upgrade")
			} else {
				fmt.Fprintln(c.Stdout, "    Run: hermes computer-use install")
			}
			return 1
		}
		fmt.Fprintln(c.Stdout, "  ✓ Runtime contract ready ("+source+").")
		return 0
	case "doctor":
		return cmdCUADoctor(c, path)
	case "permissions":
		if sub == "grant" {
			if cuaPlatform != "darwin" {
				fmt.Fprintln(c.Stdout, "Computer Use permissions are a macOS concept; nothing to grant here.")
				return 64
			}
			if path == "" {
				fmt.Fprintln(c.Stdout, "cua-driver: not installed. Run: hermes computer-use install")
				return 2
			}
			fmt.Fprintln(c.Stdout, "Requesting Accessibility + Screen Recording for CuaDriver.\nmacOS will show a dialog attributed to CuaDriver (com.trycua.driver) — approve it, then return here.")
			raw, code := cuaRun(3*time.Minute, path, "permissions", "grant")
			fmt.Fprint(c.Stdout, redact.Force(peerDisplay(raw)))
			return code
		}
		return cmdCUAPermissions(c, path, issue)
	}
	return 2
}

func cuaProbe(binary string, args ...string) map[string]any {
	raw, _ := cuaRun(12*time.Second, binary, args...)
	var row map[string]any
	if json.Unmarshal([]byte(raw), &row) != nil {
		return nil
	}
	return row
}

func cuaText(v any) string { s, _ := v.(string); return redact.Force(peerDisplay(s)) }
func cuaNullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func cmdCUAPermissions(c *Ctx, path, issue string) int {
	grantable := cuaPlatform == "darwin" && issue == ""
	result := map[string]any{"platform": cuaPlatform, "platform_supported": cuaPlatform == "darwin" || cuaPlatform == "linux" || cuaPlatform == "win32", "can_grant": grantable, "installed": path != "", "version": nil, "ready": nil, "checks": []any{}, "source": nil, "error": cuaNullable(issue), "accessibility": nil, "screen_recording": nil, "screen_recording_capturable": nil}
	if path != "" {
		version, _ := cuaRun(5*time.Second, path, "--version")
		result["version"] = cuaNullable(strings.TrimSpace(cuaText(version)))
		report := cuaProbe(path, "doctor", "--json")
		var probes []map[string]string
		list, _ := report["probes"].([]any)
		for _, v := range list {
			if item, ok := v.(map[string]any); ok {
				probes = append(probes, map[string]string{"label": cuaText(item["label"]), "message": cuaText(item["message"]), "status": cuaText(item["status"])})
			}
		}
		if len(probes) > 0 {
			result["checks"] = probes
		}
		if grantable {
			record := cuaProbe(path, "permissions", "status", "--json")
			if record == nil {
				result["error"] = "cua-driver permissions status failed: invalid response"
			} else {
				for _, key := range []string{"accessibility", "screen_recording", "screen_recording_capturable"} {
					if v, ok := record[key].(bool); ok {
						result[key] = v
					}
				}
				if src, ok := record["source"].(map[string]any); ok {
					result["source"] = src
				}
				result["ready"] = result["accessibility"] == true && result["screen_recording"] == true
			}
		} else if report != nil {
			result["ready"] = report["ok"] == true
		}
	}
	if boolArg(c, "json") {
		cuaJSON(c.Stdout, result)
	} else if result["platform_supported"] != true {
		fmt.Fprintf(c.Stdout, "Computer Use is not supported on %s.\n", cuaPlatform)
	} else if path == "" {
		fmt.Fprintln(c.Stdout, "cua-driver: not installed. Run: hermes computer-use install")
	} else {
		version := cuaText(result["version"])
		if version == "" {
			version = "installed"
		}
		fmt.Fprintf(c.Stdout, "cua-driver: %s (%s)\n", version, cuaPlatform)
		glyph := func(key string) string {
			switch result[key] {
			case true:
				return "✅"
			case false:
				return "❌"
			}
			return "•"
		}
		if grantable {
			fmt.Fprintf(c.Stdout, "  %s Accessibility\n  %s Screen Recording\n", glyph("accessibility"), glyph("screen_recording"))
			if result["ready"] != true {
				fmt.Fprintln(c.Stdout, "  Grant: hermes computer-use permissions grant")
			}
		} else {
			fmt.Fprintf(c.Stdout, "  %s driver health (no permission toggles on %s)\n", glyph("ready"), cuaPlatform)
		}
		checks, _ := result["checks"].([]map[string]string)
		for _, check := range checks {
			if check["status"] != "ok" {
				fmt.Fprintf(c.Stdout, "  ⚠ %s: %s\n", check["label"], check["message"])
			}
		}
		if result["error"] != nil {
			fmt.Fprintln(c.Stdout, "  ⚠ "+cuaText(result["error"]))
		}
	}
	if result["ready"] == true {
		return 0
	}
	return 1
}

var cuaHealthReport = readCUAHealthReport

// Use the documented health_report call only. A diagnostic must never invoke
// input, accessibility or screenshot tools as a fallback.
func readCUAHealthReport(path string, args map[string]any) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "mcp")
	cmd.Env = cuaEnv()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil
	}
	if cmd.Start() != nil {
		return nil
	}
	defer func() { _ = stdin.Close(); cancel(); _ = cmd.Wait() }()
	encoder := json.NewEncoder(stdin)
	reader := bufio.NewScanner(stdout)
	reader.Buffer(make([]byte, 8192), 1<<20)
	for i, method := range []string{"initialize", "tools/call"} {
		params := map[string]any{}
		if i == 1 {
			params = map[string]any{"name": "health_report", "arguments": args}
		}
		if encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": i + 1, "method": method, "params": params}) != nil || !reader.Scan() {
			return nil
		}
		var rpc struct {
			ID     int
			Result struct {
				Structured map[string]any `json:"structuredContent"`
				Content    []struct{ Type, Text string }
			}
			Error any
		}
		if json.Unmarshal(reader.Bytes(), &rpc) != nil || rpc.ID != i+1 || rpc.Error != nil {
			return nil
		}
		if i == 1 {
			report := rpc.Result.Structured
			if report == nil {
				for _, part := range rpc.Result.Content {
					if part.Type == "text" && json.Unmarshal([]byte(part.Text), &report) == nil {
						break
					}
				}
			}
			if report["schema_version"] == nil || report["overall"] == nil {
				return nil
			}
			return report
		}
	}
	return nil
}

func cmdCUADoctor(c *Ctx, path string) int {
	if path == "" {
		fmt.Fprintln(c.Stdout, "cua-driver: not installed (looked for 'cua-driver (PATH and canonical install paths)').\n  Run: hermes computer-use install")
		return 2
	}
	filters := map[string]any{}
	for _, k := range []string{"include", "skip"} {
		if values := stringListArg(c, k); len(values) > 0 {
			filters[k] = values
		}
	}
	report := cuaHealthReport(path, filters)
	if report == nil {
		// Older drivers predate health_report and expose their health as probes.
		cli := cuaProbe(path, "doctor", "--json")
		if cli == nil {
			fmt.Fprintln(c.Stderr, "cua-driver health_report failed: no valid report")
			return 2
		}
		var checks []any
		probes, _ := cli["probes"].([]any)
		for _, raw := range probes {
			if check, ok := raw.(map[string]any); ok {
				status := "fail"
				if check["status"] == "ok" {
					status = "pass"
				}
				checks = append(checks, map[string]any{"name": cuaText(check["label"]), "message": cuaText(check["message"]), "status": status})
			}
		}
		overall := "failed"
		if cli["ok"] == true {
			overall = "ok"
		}
		report = map[string]any{"schema_version": 1, "platform": cuaPlatform, "checks": checks, "overall": overall}
	}
	version, _ := cuaRun(5*time.Second, path, "--version")
	version = strings.TrimSpace(cuaText(version))
	driver := cuaText(report["driver_version"])
	token := regexp.MustCompile(`[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][\w.]+)?`)
	mismatch := driver != "" && version != "" && token.FindString(driver) != token.FindString(version)
	report["hermes_identity"] = map[string]any{"resolved_binary": path, "cli_version": cuaNullable(version), "health_report_driver_version": cuaNullable(driver), "version_mismatch": mismatch}
	if boolArg(c, "json") {
		cuaJSON(c.Stdout, report)
	} else {
		if version == "" {
			version = driver
		}
		overall := cuaText(report["overall"])
		symbol := map[string]string{"ok": "✅", "degraded": "⚠️", "failed": "❌", "pass": "✅", "fail": "❌", "skip": "⏭️"}
		fmt.Fprintf(c.Stdout, "%s cua-driver %s on %s — %s\n  binary: %s\n", symbol[overall], version, cuaText(report["platform"]), overall, peerDisplay(path))
		if mismatch {
			fmt.Fprintf(c.Stdout, "  ⚠️ version mismatch: health_report says '%s' but binary --version is '%s'\n", driver, version)
		}
		checks, _ := report["checks"].([]any)
		for _, raw := range checks {
			if row, ok := raw.(map[string]any); ok {
				fmt.Fprintf(c.Stdout, "  %s %s: %s\n", symbol[cuaText(row["status"])], cuaText(row["name"]), cuaText(row["message"]))
				if hint := cuaText(row["hint"]); hint != "" {
					fmt.Fprintln(c.Stdout, "      → "+hint)
				}
			}
		}
	}
	if report["overall"] == "ok" {
		return 0
	}
	return 1
}
