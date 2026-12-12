package slash

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Text exported by scripts/dump_slash_prompts.py. Only the command arguments,
// project location and existing project instructions vary at runtime.
//
//go:embed prompts.json
var promptText []byte
var promptTemplates map[string]string

func init() {
	if err := json.Unmarshal(promptText, &promptTemplates); err != nil {
		panic(err)
	}
	for _, name := range []string{"plan", "learn", "init"} {
		implemented[name] = func(arg, raw string, env *Env) Result {
			cwd := env.WorkingDir
			if name == "init" && env.SessionCWD != nil {
				if dir := env.SessionCWD(); isDirectory(dir) {
					cwd = dir
				}
			}
			return Result{Prompt: CommandPrompt(name, arg, cwd)}
		}
	}
}

func isDirectory(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func CommandPrompt(name, arg, cwd string) string {
	if name == "plan" || name == "learn" {
		return renderPrompt(name, arg, "", nil)
	}
	if name != "init" {
		return ""
	}
	if !isDirectory(cwd) {
		cwd = os.Getenv("TERMINAL_CWD")
	}
	if !isDirectory(cwd) {
		cwd, _ = os.Getwd()
	}
	cwd, _ = filepath.Abs(cwd)
	var existing *string
	// A project symlink must not turn /init into an arbitrary local file read.
	if root, err := os.OpenRoot(cwd); err == nil {
		defer root.Close()
		if st, e := root.Lstat("AGENTS.md"); e == nil && st.Mode().IsRegular() {
			if b, e := root.ReadFile("AGENTS.md"); e == nil {
				text := strings.TrimPrefix(strings.ToValidUTF8(string(b), "\uFFFD"), "\uFEFF")
				text = strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(text)
				existing = &text
			}
		}
	}
	return renderPrompt("init", arg, cwd, existing)
}

func renderPrompt(name, arg, cwd string, existing *string) string {
	arg = strings.TrimSpace(arg)
	if name == "plan" || name == "learn" {
		request := promptTemplates[name+"_empty"]
		if arg != "" {
			request = strings.ReplaceAll(promptTemplates[name+"_request"], "@@NOTE@@", arg)
		}
		return strings.ReplaceAll(promptTemplates[name], "@@REQUEST@@", request)
	}
	content := ""
	if existing != nil {
		name = "merge"
		content = *existing
	}
	pattern := promptTemplates[name]
	if arg != "" {
		pattern += promptTemplates["notes"]
	}
	return strings.NewReplacer("@@EXISTING@@", content, "@@NOTE@@", arg, "@@WORK@@/AGENTS.md", strings.TrimSuffix(cwd, "/")+"/AGENTS.md", "@@WORK@@", cwd).Replace(pattern)
}
