package cli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/lsp"
)

func init() {
	Register("lsp", cmdLspStatus) // bare `hermes lsp` → status
	Register("lsp status", cmdLspStatus)
	Register("lsp list", cmdLspList)
	Register("lsp install", cmdLspInstall)
	Register("lsp install-all", cmdLspInstallAll)
	Register("lsp restart", cmdLspRestart)
	Register("lsp which", cmdLspWhich)
}

func cmdLspStatus(c *Ctx) int {
	info := lsp.LoadServiceInfo()
	if boolArg(c, "json") {
		fmt.Fprint(c.Stdout, lsp.FormatStatusJSON(info))
		return 0
	}
	fmt.Fprint(c.Stdout, lsp.FormatStatus(info))
	return 0
}

func cmdLspList(c *Ctx) int {
	fmt.Fprint(c.Stdout, lsp.FormatList(boolArg(c, "installed_only")))
	return 0
}

func cmdLspInstall(c *Ctx) int {
	serverID := strArg(c, "server")
	pkg := lsp.RecipePkgFor(serverID)
	if lsp.StatusForServer(serverID) == "installed" {
		fmt.Fprintf(c.Stdout, "%s already installed\n", serverID)
		return 0
	}
	fmt.Fprintf(c.Stdout, "installing %s (pkg=%s) ...\n", serverID, pkg)
	if f, ok := c.Stdout.(*os.File); ok {
		_ = f.Sync()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	binPath := lsp.TryInstall(ctx, pkg)
	if binPath != "" {
		fmt.Fprintf(c.Stdout, "installed: %s\n", binPath)
		return 0
	}
	if lsp.RecipeIsManual(pkg) {
		fmt.Fprintf(c.Stderr, "%s: this server requires a manual install. See documentation.\n", serverID)
	} else {
		fmt.Fprintf(c.Stderr, "%s: install failed (see logs).\n", serverID)
	}
	return 1
}

func cmdLspInstallAll(c *Ctx) int {
	includeManual := boolArg(c, "include_manual")
	rc := 0
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	for _, s := range lsp.BuiltinServers() {
		pkg := lsp.RecipePkgFor(s.ID)
		r, ok := lsp.LookupRecipe(pkg)
		if !ok {
			continue
		}
		if r.Strategy == "manual" && !includeManual {
			continue
		}
		if lsp.StatusForServer(s.ID) == "installed" {
			fmt.Fprintf(c.Stdout, "  %-24s already installed\n", s.ID)
			continue
		}
		fmt.Fprintf(c.Stdout, "  installing %s (pkg=%s) ... ", s.ID, pkg)
		if f, ok := c.Stdout.(*os.File); ok {
			_ = f.Sync()
		}
		path := lsp.TryInstall(ctx, pkg)
		if path != "" {
			fmt.Fprintf(c.Stdout, "ok (%s)\n", path)
		} else {
			fmt.Fprint(c.Stdout, "FAILED\n")
			rc = 1
		}
	}
	return rc
}

func cmdLspRestart(c *Ctx) int {
	// Fresh CLI process has no live clients; message matches official shutdown_service().
	fmt.Fprintln(c.Stdout, "LSP service shut down. Next edit will respawn clients.")
	return 0
}

func cmdLspWhich(c *Ctx) int {
	serverID := strArg(c, "server")
	resolved := lsp.WhichBinary(serverID)
	if resolved != "" {
		fmt.Fprintln(c.Stdout, resolved)
		return 0
	}
	fmt.Fprintf(c.Stderr, "%s: not installed\n", serverID)
	return 1
}
