package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

var (
	installMu      sync.Mutex
	installResults = map[string]*string{} // nil pointer value means miss cached as nil
)

// BinDir is official hermes_lsp_bin_dir: HERMES_HOME/lsp/bin (created).
func BinDir() string {
	p := filepath.Join(home.Dir(), "lsp", "bin")
	_ = os.MkdirAll(p, 0o700)
	return p
}

// StagingDir is HERMES_HOME/lsp (parent of bin).
func StagingDir() string {
	p := filepath.Join(home.Dir(), "lsp")
	_ = os.MkdirAll(p, 0o700)
	return p
}

func npmBinDir() string {
	return filepath.Join(StagingDir(), "node_modules", ".bin")
}

// ExistingBinary probes HERMES_HOME/lsp/bin then PATH for name (official _existing_binary).
func ExistingBinary(name string) string {
	if name == "" {
		return ""
	}
	for _, dir := range []string{BinDir(), npmBinDir()} {
		cand := filepath.Join(dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() && isExecutable(cand) {
			return cand
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return st.Mode()&0o111 != 0
}

// DetectStatus is official detect_status: installed | missing | manual-only.
func DetectStatus(pkg string) string {
	r, ok := LookupRecipe(pkg)
	bin := pkg
	if ok && r.Bin != "" {
		bin = r.Bin
	}
	if ExistingBinary(bin) != "" {
		return "installed"
	}
	if ok && r.Strategy == "manual" {
		return "manual-only"
	}
	return "missing"
}

// StatusForServer is official _status_for for a built-in server_id.
func StatusForServer(serverID string) string {
	return DetectStatus(RecipePkgFor(serverID))
}

// TryInstall is official try_install(pkg, "auto"): return binary path or "".
// Installer subprocesses go through proc.Run (no custom runner).
func TryInstall(ctx context.Context, pkg string) string {
	installMu.Lock()
	if cached, ok := installResults[pkg]; ok {
		installMu.Unlock()
		if cached == nil {
			return ""
		}
		return *cached
	}
	installMu.Unlock()

	path := doInstall(ctx, pkg)

	installMu.Lock()
	if path == "" {
		installResults[pkg] = nil
	} else {
		p := path
		installResults[pkg] = &p
	}
	installMu.Unlock()
	return path
}

// ResetInstallCache clears the in-process install cache (tests).
func ResetInstallCache() {
	installMu.Lock()
	installResults = map[string]*string{}
	installMu.Unlock()
}

func doInstall(ctx context.Context, pkg string) string {
	r, ok := LookupRecipe(pkg)
	if !ok {
		if p, err := exec.LookPath(pkg); err == nil {
			return p
		}
		return ""
	}
	binName := r.Bin
	if binName == "" {
		binName = pkg
	}
	if existing := ExistingBinary(binName); existing != "" {
		return existing
	}
	if r.Strategy == "manual" {
		return ""
	}
	switch r.Strategy {
	case "npm":
		return installNPM(ctx, r, binName)
	case "go":
		return installGo(ctx, r, binName)
	default:
		return ""
	}
}

func scrubEnvSlice() []string {
	base := map[string]string{}
	for _, e := range os.Environ() {
		if k, v, ok := strings.Cut(e, "="); ok {
			base[k] = v
		}
	}
	scrubbed := proc.ScrubEnv(base, nil)
	out := make([]string, 0, len(scrubbed))
	for k, v := range scrubbed {
		out = append(out, k+"="+v)
	}
	return out
}

func installNPM(ctx context.Context, r Recipe, binName string) string {
	pm, err := exec.LookPath("npm")
	if err != nil {
		return ""
	}
	staging := StagingDir()
	targets := append([]string{r.Pkg}, r.ExtraPkgs...)
	argv := append([]string{pm, "install", "--prefix", staging, "--silent", "--no-fund", "--no-audit"}, targets...)
	res := proc.Run(ctx, proc.Cmd{
		Argv:    argv,
		Env:     scrubEnvSlice(),
		Timeout: 300 * time.Second,
	})
	if res.Err != nil || res.ExitCode != 0 {
		return ""
	}
	found := filepath.Join(staging, "node_modules", ".bin", binName)
	if st, err := os.Stat(found); err != nil || st.IsDir() {
		return ""
	}
	return linkIntoBin(found)
}

func installGo(ctx context.Context, r Recipe, binName string) string {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return ""
	}
	staging := BinDir()
	env := scrubEnvSlice()
	env = append(env, "GOBIN="+staging)
	res := proc.Run(ctx, proc.Cmd{
		Argv:    []string{goBin, "install", r.Pkg},
		Env:     env,
		Timeout: 600 * time.Second,
	})
	if res.Err != nil || res.ExitCode != 0 {
		return ""
	}
	p := filepath.Join(staging, binName)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return ""
	}
	return p
}

func linkIntoBin(target string) string {
	link := filepath.Join(BinDir(), filepath.Base(target))
	if _, err := os.Lstat(link); err == nil {
		return link
	}
	if err := os.Symlink(target, link); err != nil {
		// copy fallback
		in, err := os.ReadFile(target)
		if err != nil {
			return target
		}
		if err := os.WriteFile(link, in, 0o755); err != nil {
			return target
		}
	}
	if _, err := os.Lstat(link); err == nil {
		return link
	}
	return target
}

// WhichBinary resolves which(server_id) the official way: recipe key = server_id (no alias).
func WhichBinary(serverID string) string {
	r, ok := LookupRecipe(serverID)
	bin := serverID
	if ok && r.Bin != "" {
		bin = r.Bin
	}
	return ExistingBinary(bin)
}

// RecipeIsManual reports whether the package recipe is manual.
func RecipeIsManual(pkg string) bool {
	r, ok := LookupRecipe(pkg)
	return ok && r.Strategy == "manual"
}

// HasAutoRecipe is true when SERVERS entry has an installable (non-manual) recipe.
func HasAutoRecipe(serverID string) bool {
	pkg := RecipePkgFor(serverID)
	r, ok := LookupRecipe(pkg)
	return ok && r.Strategy != "manual" && r.Strategy != ""
}
