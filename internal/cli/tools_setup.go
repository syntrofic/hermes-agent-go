package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/toolsets"
)

var toolCatalog = toolsets.ReadProviderCatalog[toolProvider]()

type toolProvider toolsets.Provider
type toolCredential = toolsets.Credential
type providerHook = toolsets.ProviderHook

func init() {
	Register("tools post-setup", cmdToolsPostSetup)
}

func cmdToolsPostSetup(c *Ctx) int {
	key := strArg(c, "post_setup_key")
	if key == "" {
		cliPrintError(c.Stdout, "Usage: hermes tools post-setup <key>")
		return 2
	}
	if !slices.Contains(toolCatalog.Keys, key) {
		cliPrintError(c.Stdout, fmt.Sprintf("Unknown post-setup key: %s. Valid keys: %s", pyval.Repr(key), strings.Join(toolCatalog.Keys, ", ")))
		return 2
	}
	cliPrintInfo(c.Stdout, "Running post-setup hook: "+key)
	if err := toolPostSetup(c, key, toolInputFD(c)); err != nil {
		cliPrintError(c.Stdout, "Post-setup failed: "+err.Error())
		return 1
	}
	cliPrintSuccess(c.Stdout, "Post-setup '"+key+"' complete")
	return 0
}

func toolPostSetup(c *Ctx, key string, fd int) error {
	w := c.Stdout
	switch key {
	case "cua_driver":
		if cmdCUAInstall(c) != 0 {
			return errors.New("cua-driver installation failed")
		}
	case "openai_codex", "xai_grok":
		toolAuthSetup(c, key, fd)
	case "chromium", "browserbase", "lightpanda":
		if browserHarnessFound() {
			cliPrintSuccess(w, "    browser_exec ready (browser-harness, bundled with Hermes)")
		} else {
			cliPrintWarning(w, "    browser-harness is missing from Hermes's Python environment")
			cliPrintInfo(w, "    Re-sync it with: hermes update")
		}
		if key == "chromium" {
			toolChromiumSetup(c)
		}
		if key == "lightpanda" {
			user, _ := os.UserHomeDir()
			for _, path := range []string{"lightpanda", filepath.Join(user, ".lightpanda", "lightpanda"), filepath.Join(user, ".local", "bin", "lightpanda"), filepath.Join(home.Dir(), "bin", "lightpanda")} {
				if file, err := exec.LookPath(path); err == nil {
					cliPrintSuccess(w, "    Lightpanda found: "+file)
					return nil
				}
			}
			cliPrintWarning(w, "    lightpanda binary not found on PATH, ~/.lightpanda or ~/.local/bin")
			cliPrintInfo(w, "    Install Lightpanda from https://lightpanda.io/docs/run-locally/installation/one-liner and make sure `lightpanda` is on PATH")
		}
	default:
		hook, ok := toolCatalog.Hooks[key]
		if !ok {
			return errors.New("unknown tool setup hook")
		}
		cliPrintInfo(w, "    "+hook.Installing)
		if err := installProviderDependencies(key, hook); err != nil {
			cliPrintWarning(w, "    "+hook.Label+" install failed: "+err.Error())
			cliPrintInfo(w, "    Retry with: hermes tools")
			return nil
		}
		cliPrintSuccess(w, "    "+hook.Label+" dependencies ready. Restart Hermes to use them.")
		for _, line := range append(slices.Clone(hook.OnInstall), hook.Always...) {
			cliPrintInfo(w, "    "+line)
		}
	}
	return nil
}

func browserHarnessFound() bool {
	if _, err := exec.LookPath("browser-harness"); err == nil {
		return true
	}
	for _, venv := range []string{os.Getenv("VIRTUAL_ENV"), filepath.Join(home.Dir(), "hermes-agent", ".venv"), filepath.Join(packageStoreRoot(), "venv")} {
		if venv == "" {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(venv, "lib", "python*", "site-packages", "browser_harness", "run.py"))
		if len(files) > 0 {
			return true
		}
	}
	return false
}

func toolChromiumSetup(c *Ctx) {
	target, _ := currentChromiumTarget()
	entry := filepath.Join(packageStoreRoot(), chromiumEntryName)
	path := ""
	if b, err := os.ReadFile("/etc/hermes/chromium-executable-path"); err == nil {
		path = strings.TrimSpace(string(b))
		if _, err = exec.LookPath(path); err != nil {
			path = ""
		}
	} else if androidBuild() {
		path, _ = exec.LookPath("chromium")
	} else {
		if err := EnsureChromium(); err != nil {
			cliPrintWarning(c.Stdout, "    Chromium install failed: "+err.Error())
			cliPrintInfo(c.Stdout, "    Retry with: hermes tools post-setup chromium")
			return
		}
		path = findChromeBinary(entry, target)
	}
	if path == "" {
		cliPrintWarning(c.Stdout, "    Chromium not found. Run: hermes tools post-setup chromium")
		return
	}
	cliPrintSuccess(c.Stdout, "    Chromium ready: "+path)
	if runtime.GOOS == "linux" && !androidBuild() {
		cliPrintInfo(c.Stdout, "    Chromium also needs system libraries supplied by your distribution.")
		cliPrintInfo(c.Stdout, "    System dependency installation guide:")
		cliPrintInfo(c.Stdout, "      https://playwright.dev/python/docs/browsers#install-system-dependencies")
	}
}

// The Go binary has no interpreter to mutate. Give each optional Python
// dependency its own environment in the managed store. Only catalog entries
// compiled into this binary can supply package specs and module names.
func installProviderDependencies(key string, hook providerHook) error {
	if !slices.Contains(toolCatalog.Keys, key) || hook.Module == "" || len(hook.Requirements) == 0 {
		return errors.New("unavailable provider dependency")
	}
	base := filepath.Join(packageStoreRoot(), "providers")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	target := filepath.Join(base, key)
	if st, err := os.Lstat(target); err == nil && !st.IsDir() {
		return errors.New("unsafe provider directory")
	}
	unlock, err := oauth.FileLock(target+".lock", 20*time.Second, "provider setup already running")
	if err != nil {
		return err
	}
	defer unlock()
	py := filepath.Join(target, "bin", "python")
	run := func(args ...string) error {
		res := proc.Run(context.Background(), proc.Cmd{Argv: args, Dir: base, Env: proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), map[string]string{"PWD": base})), Timeout: 5 * time.Minute, MaxOutput: 65536})
		if res.TimedOut {
			return errors.New("provider dependency setup timed out")
		}
		if res.Err != nil {
			return res.Err
		}
		if res.ExitCode != 0 {
			return fmt.Errorf("%s exited with status %d", filepath.Base(args[0]), res.ExitCode)
		}
		return nil
	}
	uv, _ := exec.LookPath("uv")
	if _, err = os.Stat(py); os.IsNotExist(err) {
		if uv != "" {
			err = run(uv, "--no-config", "venv", target)
		} else {
			err = run("python3", "-I", "-m", "venv", target)
		}
		if err != nil {
			return err
		}
	}
	args := []string{py, "-I", "-m", "pip", "--isolated", "install", "--disable-pip-version-check"}
	if uv != "" {
		args = []string{uv, "--no-config", "pip", "install", "--python", py}
	}
	if err = run(append(args, hook.Requirements...)...); err != nil {
		return err
	}
	return run(py, "-I", "-c", "import importlib.util,sys; sys.exit(importlib.util.find_spec(sys.argv[1]) is None)", hook.Module)
}

func toolHasAuth(provider string) bool {
	store := oauth.DefaultStore()
	if state, err := store.ProviderState(provider); err == nil && state != nil {
		if authString(state, "access_token") != "" {
			return true
		}
		if value, _ := config.GetNested(state, []string{"tokens", "access_token"}); value != nil && value != "" {
			return true
		}
	}
	if doc, err := store.Load(); err == nil && doc != nil {
		v, _ := config.GetNested(doc, []string{"credential_pool", provider})
		pool, _ := v.([]any)
		for _, item := range pool {
			if row, ok := item.(*pyval.Map); ok && authString(row, "access_token") != "" {
				return true
			}
		}
	}
	return false
}

func toolAuthSetup(c *Ctx, key string, fd int) {
	codex := key == "openai_codex"
	provider := "xai-oauth"
	if codex {
		provider = "openai-codex"
	}
	w := c.Stdout
	if toolHasAuth(provider) {
		msg := "    xAI will use your xAI Grok OAuth (SuperGrok / Premium+) credentials"
		if codex {
			msg = "    Image generation will use your existing Codex/ChatGPT OAuth credentials"
		}
		cliPrintSuccess(w, msg)
		return
	}
	if !codex && toolEnv("XAI_API_KEY") != "" {
		cliPrintSuccess(w, "    xAI will use your existing XAI_API_KEY")
		return
	}
	prompt := "    How do you want xAI to authenticate?"
	choices := []string{"Sign in with xAI Grok OAuth (SuperGrok / Premium+) — browser login", "Paste an xAI API key (console.x.ai)", "Skip — configure later via `hermes auth add xai-oauth`"}
	if codex {
		cliPrintInfo(w, "    OpenAI (Codex auth) needs credentials.")
		prompt = "    How do you want to sign in?"
		choices = []string{"Sign in with ChatGPT/Codex OAuth — browser login", "Skip — configure later via `hermes auth add openai-codex`"}
	} else {
		cliPrintInfo(w, "    xAI needs credentials. Choose one:")
	}
	if fd < 0 {
		cliPrintInfo(w, "    No terminal to sign in from. Run: hermes auth add "+provider)
		return
	}
	pick, ok := toolChoice(c, fd, prompt, choices, 0)
	if !ok {
		return
	}
	if !codex && pick == 1 {
		toolSecret(c, fd, toolCredential{Key: "XAI_API_KEY", Prompt: "xAI API key"}, false)
		return
	}
	if pick != 0 {
		return
	}
	if !toolOAuth(c, provider) {
		cliPrintWarning(w, "    Sign-in did not complete. Run later: hermes auth add "+provider)
		return
	}
	cliPrintSuccess(w, "    Logged in — "+provider+" credentials saved")
}

func toolOAuth(c *Ctx, provider string) bool {
	_, state, err := authOAuthLogin(c, provider)
	if err != nil || state == nil {
		return false
	}
	// Setup authenticates this tool. It must not change the active chat model.
	return oauth.DefaultStore().Update(func(doc *pyval.Map) (bool, error) {
		oauth.StoreProviderState(doc, provider, state, false)
		return true, nil
	}) == nil
}
