package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var inlineSkillShell = regexp.MustCompile("!`([^`\\n]+)`")

// Skill text is decoded the same way on every host (utf-8-sig, universal
// newlines, replacement of malformed bytes). Linked files are never expanded.
func decodeSkillText(data []byte) string {
	s := strings.TrimPrefix(string(data), "\ufeff")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return strings.ToValidUTF8(s, "\ufffd")
}

func preprocessSkillText(text, dir string, env Env) string {
	if !strings.Contains(text, "!`") && !strings.Contains(text, "${HERMES_") {
		return text
	}
	template, inline, timeout := true, false, 10
	if cfg, err := config.LoadUser(filepath.Join(env.HermesHome, "config.yaml")); err == nil && cfg != nil {
		if opts, ok := cfg.M["skills"].(*pyval.Map); ok && opts != nil {
			template = opts.M["template_vars"] != false
			inline = opts.M["inline_shell"] == true
			if n, err := fmt.Sscan(fmt.Sprint(opts.M["inline_shell_timeout"]), &timeout); err != nil || n != 1 || timeout == 0 {
				timeout = 10
			}
		}
	}
	if template {
		pairs := []string{"${HERMES_SKILL_DIR}", dir}
		if env.TaskID != "" {
			pairs = append(pairs, "${HERMES_SESSION_ID}", env.TaskID)
		}
		text = strings.NewReplacer(pairs...).Replace(text)
	}
	if !inline || !strings.Contains(text, "!`") || untrustedHubSkill(dir, env) {
		return text
	}
	return inlineSkillShell.ReplaceAllStringFunc(text, func(token string) string {
		cmd := strings.TrimSpace(token[2 : len(token)-1])
		if cmd == "" {
			return ""
		}
		return runSkillShell(cmd, dir, env, max(1, timeout))
	})
}

// Community installs remain inert even when skills.inline_shell is enabled.
// Each skills tree owns its lock file, including external profile directories.
func untrustedHubSkill(dir string, env Env) bool {
	path, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return true
	}
	local := resolveExistingOrJoin(skillsDir(env))
	for root := path; root != filepath.Dir(root); root = filepath.Dir(root) {
		if filepath.Base(root) != "skills" && root != local {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, ".hub", "lock.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return true
		}
		var lock struct {
			Installed map[string]struct {
				Trust string `json:"trust_level"`
				Path  string `json:"install_path"`
			} `json:"installed"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &lock) != nil || lock.Installed == nil {
			return true
		}
		for _, entry := range lock.Installed {
			if entry.Trust != "community" || entry.Path == "" {
				continue
			}
			install := entry.Path
			if !filepath.IsAbs(install) {
				install = filepath.Join(root, install)
			}
			target, err := resolvePotentialPath(install)
			if err != nil || pathUnder(path, target) {
				return true
			}
		}
	}
	return false
}

func runSkillShell(cmd, dir string, env Env, timeout int) string {
	if !containsString(env.ValidNames, "terminal") {
		return "[inline-shell refused: terminal unavailable in this session]"
	}
	if msg := terminalFloor(cmd, env); msg != "" {
		return "[inline-shell refused: " + msg + "]"
	}
	if v := detectCommand(cmd); v.Hardline || v.Dangerous && !env.YoloEnabled() {
		return "[inline-shell refused: " + v.Desc + "]"
	}
	if msg := rejectInlineBackground(cmd); msg != "" {
		return "[inline-shell refused: " + msg + "]"
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		return "[inline-shell error: bash not found]"
	}
	if int64(timeout) > (1<<63-1)/int64(time.Second) {
		return "[inline-shell error: invalid timeout]"
	}
	result := proc.Run(context.Background(), proc.Cmd{Argv: []string{bash, "-c", cmd}, Dir: dir, Env: mergeTermEnv(nil), Timeout: time.Duration(timeout) * time.Second, MaxOutput: 4 << 20})
	if result.TimedOut {
		return fmt.Sprintf("[inline-shell timeout after %ds: %s]", timeout, cmd)
	}
	if result.Err != nil {
		return "[inline-shell error: " + result.Err.Error() + "]"
	}
	out := strings.TrimRight(decodeSkillText(result.Stdout), "\n")
	if out == "" {
		out = strings.TrimRight(decodeSkillText(result.Stderr), "\n")
	}
	if out == "" && result.ExitCode != 0 {
		return fmt.Sprintf("[inline-shell exit %d with no output: %s]", result.ExitCode, cmd)
	}
	out = redact.SensitiveText(out, redact.Options{})
	chars := []rune(out)
	if len(chars) <= 4000 {
		return out
	}
	marker := func(omitted int) string {
		return "⟪HERMES-CONTEXT-COMPRESSION: " + commaInt(omitted) + " of " + commaInt(len(chars)) + " chars omitted here by Hermes's context compressor.⟫"
	}
	head := strings.TrimRightFunc(string(chars[:4000-len([]rune(marker(len(chars))))]), unicode.IsSpace)
	return head + marker(len(chars)-len([]rune(head)))
}
