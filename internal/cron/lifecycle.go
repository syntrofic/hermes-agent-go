package cron

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dlclark/regexp2"
)

// Official typography from cron.lifecycle_guard.GatewayLifecycleBlocked.
const GatewayLifecycleBlockedMessage = "Blocked: cron job contains a gateway lifecycle command or persistent launchctl submit operation. This is blocked to prevent agent-driven SIGTERM-respawn loops under launchd/systemd supervision (#30719). Run `hermes gateway restart` from a shell outside the running gateway instead."

const HostInterpreterKillMessage = "Blocked: this command kills every process whose image/name matches the Python interpreter, which is the process hosting this gateway (and this command). Stop only the process you own instead: process(action=\"kill\", session_id=\"proc_…\") for a background job Hermes started, or kill/taskkill by its explicit PID."

const CloudScriptBlockedMessage = "Blocked: the cron script lives on a cloud-synced path (iCloud Drive / ~/Library/CloudStorage). Opening an evicted FileProvider placeholder can hang the guard's preflight scan indefinitely, so it is refused without being read. Move the script to a local, non-cloud path (e.g. ~/.hermes/scripts/) and recreate the job."

const maxLifecycleScanBytes = 1 << 20

// Official Branches A–D from _GATEWAY_LIFECYCLE_PATTERN (regexp2 for the lookbehind).
const gatewayLifecyclePattern = `(?i)` +
	`(?:(?<![/\w.\-])hermes(?:\.(?:exe|cmd|bat|com|ps1))?\s+gateway\s+(?:restart|stop|uninstall)\b)` +
	`|(?:launchctl\s+(?:kickstart|unload|load|stop|restart|submit|bootstrap|bootout|remove|disable)\b[^\n]*\bhermes[.\-]?gateway)` +
	`|(?:systemctl\s+(?:-\S+\s+)*(?:restart|stop|start)\b[^\n]*\bhermes[.\-]?gateway)` +
	`|(?:\b(?:p?kill|taskkill|stop-process)\b[^\n]*\bhermes\b[^\n]*\bgateway)` +
	`|(?:\b(?:p?kill|taskkill|stop-process)\b[^\n]*\bgateway\b[^\n]*\bhermes)`

// Conservative Branch E subset: command-shaped killers whose target is a Python interpreter image.
const interpreterKillPattern = `(?i)(?:^|[\s;&|])(?:sudo\s+)?(?:(?:p?kill(?:all)?|taskkill|stop-process)\b[^\n]*\bpython(?:w)?(?:\d+(?:\.\d+)*)?(?:\.exe)?\b)`

var (
	gatewayLifecycleRE = mustRE(gatewayLifecyclePattern)
	interpreterKillRE  = mustRE(interpreterKillPattern)
)

func mustRE(p string) *regexp2.Regexp {
	re, err := regexp2.Compile(p, regexp2.None)
	if err != nil {
		panic(err)
	}
	return re
}

func GatewayLifecycleError() error {
	return fmt.Errorf("%s", GatewayLifecycleBlockedMessage)
}

func HostInterpreterKillError() error {
	return fmt.Errorf("%s", HostInterpreterKillMessage)
}

func CloudScriptError() error {
	return fmt.Errorf("%s", CloudScriptBlockedMessage)
}

// CheckGatewayLifecycle is official check_gateway_lifecycle for the portable
// subset: Branches A–D on prompt + script text, a conservative Branch E
// interpreter-image kill scan, a 1 MiB fail-closed read, and a cloud-path
// refusal. The official script-reference walk, heredoc masker, profile-flag
// variant, and token-accurate Branch E remain leftovers (fail closed on the
// patterns that are ported; not silently dropped as a permission).
func CheckGatewayLifecycle(prompt, script, hermesHome string) error {
	combined := prompt
	if strings.TrimSpace(script) != "" {
		abs := resolveCronScript(hermesHome, script)
		if abs != "" && onCloudPath(abs) {
			return CloudScriptError()
		}
		if abs != "" {
			text, err := readScriptForScan(abs)
			if err != nil {
				return fmt.Errorf("Blocked: the lifecycle guard could not scan this cron job or referenced script: %s. Nothing in the job is known to contain a gateway lifecycle command, but a script the job executes must be scannable (a regular text file under 1 MiB) before it can run.", err.Error())
			}
			if text != "" {
				combined = combined + "\n" + text
			}
		}
	}
	if ok, _ := gatewayLifecycleRE.MatchString(combined); ok {
		return GatewayLifecycleError()
	}
	if ok, _ := interpreterKillRE.MatchString(combined); ok {
		return HostInterpreterKillError()
	}
	return nil
}

func resolveCronScript(hermesHome, script string) string {
	s := strings.TrimSpace(script)
	if s == "" || looksAbsolute(s) || strings.HasPrefix(s, "~") || strings.Contains(s, "..") {
		if looksAbsolute(s) {
			return s
		}
		return ""
	}
	return filepath.Join(hermesHome, "scripts", filepath.FromSlash(s))
}

func onCloudPath(path string) bool {
	slash := filepath.ToSlash(path)
	lower := strings.ToLower(slash)
	return strings.Contains(slash, "/Library/CloudStorage/") ||
		strings.Contains(slash, "/Mobile Documents/") ||
		strings.Contains(lower, "icloud")
}

func readScriptForScan(path string) (string, error) {
	fi, err := os.Stat(path)
	if err != nil {
		// Official _read_script_for_scanning: missing file is not a refusal
		// by itself (create validation already requires existence on the
		// CLI/tool path). Do not fail closed as "unscannable" here.
		return "", nil
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular text file")
	}
	if fi.Size() > maxLifecycleScanBytes {
		return "", fmt.Errorf("file exceeds 1 MiB")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("unreadable")
	}
	return string(raw), nil
}
