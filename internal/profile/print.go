package profile

import (
	"fmt"
	"io"
)

// PrintReceipt writes the official `hermes profile create` stdout for a receipt.
func PrintReceipt(w io.Writer, name string, req Request, made Receipt, noAlias, isolatedAuth, noCredentials bool) {
	fmt.Fprintf(w, "\nProfile '%s' created at %s\n", name, made.Path)
	cloned := !req.Fresh()
	if cloned {
		if req.CloneAll {
			fmt.Fprintf(w, "Full copy from %s (excluding session history, cron jobs, backups, and snapshots).\n", made.SourceLabel)
		} else {
			fmt.Fprintf(w, "Cloned config, .env, SOUL.md, and skills from %s.\n", made.SourceLabel)
			if len(made.ClonedPlugins) > 0 {
				fmt.Fprintf(w, "Cloned installed plugins too: %s.\n", joinComma(made.ClonedPlugins))
			}
			if made.MemoryProvider != nil && *made.MemoryProvider != "" {
				fmt.Fprintf(w, "Cloned memory provider config (%s) too.\n", *made.MemoryProvider)
			}
		}
		if req.SyncImports {
			fmt.Fprintf(w, "Import sources carried over — `hermes -p %s import-agent --sync` keeps pulling the same Claude Code / Codex trees.\n", name)
		}
		cloneFlag := "--clone"
		if req.CloneAll {
			cloneFlag = "--clone-all"
		}
		if !req.CloneChannels {
			for _, line := range formatStrippedNotice(name, made.ChannelsLeftBehind, cloneFlag) {
				fmt.Fprintln(w, line)
			}
		}
	} else {
		if made.SkillsOptedOut {
			fmt.Fprintln(w, "No bundled skills seeded (--no-skills). Delete .no-bundled-skills in the profile to opt back in.")
		} else if made.SkillsSynced != nil {
			fmt.Fprintf(w, "%d bundled skills synced.\n", *made.SkillsSynced)
		} else {
			fmt.Fprintf(w, "⚠ Skills could not be seeded. Run `%s update` to retry.\n", name)
		}
	}
	if !noAlias {
		if made.AliasCollision != nil && *made.AliasCollision != "" {
			fmt.Fprintf(w, "\n⚠ Cannot create alias '%s' — %s\n", name, *made.AliasCollision)
			fmt.Fprintf(w, "  Choose a custom alias:  hermes profile alias %s --name <custom>\n", name)
			fmt.Fprintf(w, "  Or access via flag:     hermes -p %s chat\n", name)
		} else if made.AliasPath != nil && *made.AliasPath != "" {
			fmt.Fprintf(w, "Wrapper created: %s\n", *made.AliasPath)
			if !wrapperDirInPATH() {
				fmt.Fprintf(w, "\n⚠ %s is not in your PATH.\n", wrapperDir())
				fmt.Fprintln(w, "  Add to your shell config (~/.bashrc or ~/.zshrc):")
				fmt.Fprintln(w, `    export PATH="$HOME/.local/bin:$PATH"`)
			}
		}
	}
	printMirrored(w, made.Mirrored, made.LaunchLabel, made.SourceLabel, !isolatedAuth && !noCredentials)
	for _, warning := range made.Warnings {
		fmt.Fprintf(w, "⚠ %s\n", warning)
	}
	fmt.Fprintln(w, "\nNext steps:")
	fmt.Fprintf(w, "  %s setup              Configure API keys and model\n", name)
	fmt.Fprintf(w, "  %s chat               Start chatting\n", name)
	if made.ServedNow != nil && *made.ServedNow {
		fmt.Fprintln(w, "  (served now by the running multiplexed gateway — add its bot token and it connects)")
	} else if made.ServedNow != nil && !*made.ServedNow {
		fmt.Fprintln(w, "  hermes gateway restart    Serve this profile from the running multiplexed gateway")
	} else {
		fmt.Fprintf(w, "  %s gateway start      Start the messaging gateway\n", name)
	}
	envOK := false
	if v, ok := made.Mirrored["env"]; ok {
		if b, ok := v.(bool); ok && b {
			envOK = true
		}
	}
	if cloned || envOK {
		fmt.Fprintf(w, "\n  Edit %s/.env for different API keys\n", made.DisplayPath)
		fmt.Fprintf(w, "  Edit %s/SOUL.md for different personality\n", made.DisplayPath)
	} else {
		fmt.Fprintf(w, "\n  ⚠ This profile has no API keys yet. Run '%s setup' first,\n", name)
		fmt.Fprintln(w, "    or it will inherit keys from your shell environment.")
		fmt.Fprintf(w, "  Edit %s/SOUL.md to customize personality\n", made.DisplayPath)
	}
	fmt.Fprintln(w)
}

func printMirrored(w io.Writer, mirrored map[string]any, launch, authLabel string, isolateHint bool) {
	if v, _ := mirrored["env"].(bool); v {
		fmt.Fprintf(w, "Copied API keys from '%s' (bot tokens and allowlists left out).\n", launch)
	}
	switch a := mirrored["auth"].(type) {
	case string:
		if a == "shared" {
			hint := ""
			if isolateHint {
				hint = " (--isolated-auth copies them)"
			}
			fmt.Fprintf(w, "Logins and subscriptions are shared with the default profile%s.\n", hint)
		}
	case bool:
		if a {
			fmt.Fprintf(w, "Copied logins from '%s' (single-use OAuth logins are still read from the default profile).\n", authLabel)
		}
	}
	if v, _ := mirrored["model_inherited"].(bool); v {
		fmt.Fprintf(w, "Model inherited from '%s'.\n", launch)
	}
}

func joinComma(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
