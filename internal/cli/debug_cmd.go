package cli

import (
	"bufio"
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/diagnostics"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var debugClient diagnostics.Client

func init() {
	Register("dump", cmdDump)
	Register("debug", cmdDebug)
	Register("debug share", cmdDebugShare)
	Register("debug delete", cmdDebugDelete)
}

func dumpPoolKeys() map[string]bool {
	result := map[string]bool{}
	pool, e := oauth.DefaultStore().ReadCredentialPool()
	if e != nil {
		return result
	}
	for _, name := range pool.Keys {
		rows, e := authRows(pool, name)
		if e != nil {
			continue
		}
		for _, row := range rows {
			if authString(row, "last_status") == oauth.StatusDead || usageToken(row) == "" {
				continue
			}
			for _, env := range authCatalog.Providers[name].Env {
				result[env] = true
			}
		}
	}
	return result
}
func cmdDump(c *Ctx) int {
	fmt.Fprint(c.Stdout, diagnostics.Dump(boolArg(c, "show_keys"), dumpPoolKeys()))
	return 0
}
func cmdDebug(c *Ctx) int {
	fmt.Fprintln(c.Stdout, diagnostics.Catalog.Usage)
	return 0
}

func debugConfirmed(c *Ctx) int {
	if boolArg(c, "yes") {
		return 1
	}
	if !stdinIsTTY(c.Stdin) {
		fmt.Fprint(c.Stderr, "ERROR: Non-interactive mode requires --yes to confirm upload.\n       This prevents accidental exposure of personal data.\n       Use --local to view the report without uploading.\n")
		return -1
	}
	fmt.Fprint(c.Stdout, "Upload debug report? [y/N] ")
	line, _ := bufio.NewReader(c.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return 1
	}
	fmt.Fprintln(c.Stdout, "Aborted.")
	return 0
}

func cmdDebugShare(c *Ctx) int {
	lines := intArg(c, "lines", 200)
	days := max(1, intArg(c, "expire", 1))
	redacted := !boolArg(c, "no_redact")
	private := boolArg(c, "nous")
	w := c.Stdout
	collect := func() diagnostics.Bundle {
		fmt.Fprintln(w, "Collecting debug report...")
		return diagnostics.Collect(lines, redacted, diagnostics.Dump(false, dumpPoolKeys()))
	}
	if boolArg(c, "local") {
		// Even a pending paste sweep does network I/O. Keep the local branch
		// offline and defer the sweep until a confirmed network operation.
		collect().PrintLocal(w)
		return 0
	}
	if private {
		fmt.Fprintln(w, diagnostics.Catalog.Private)
		if !redacted {
			fmt.Fprint(w, "⚠️  --no-redact is set: secrets in your logs will NOT be redacted before upload.\n\n")
		}
	} else {
		fmt.Fprintln(w, diagnostics.Catalog.Public)
		if !redacted {
			fmt.Fprint(w, "Note: --no-redact only affects --nous; the public summary never carries log text.\n\n")
		}
	}
	switch debugConfirmed(c) {
	case 0:
		return 0
	case -1:
		return 1
	}
	debugClient.Sweep()
	if private {
		bundle := collect()
		fmt.Fprintln(w, "Uploading to Nous diagnostics storage...")
		reply, e := debugClient.SharePrivate(bundle, redacted)
		if e != nil {
			fmt.Fprintf(c.Stderr, "\nNous upload failed: %v\n\nThe Nous diagnostics service may be unavailable or not yet provisioned.\nRun `hermes debug share --local` to print the report instead, or `hermes debug share` to upload to a public paste service.\n\n", e)
			return 1
		}
		fmt.Fprintln(w, "\nDebug bundle uploaded to Nous (private):")
		if reply.ViewURL != "" {
			fmt.Fprintln(w, "  View URL  "+reply.ViewURL)
		} else {
			fmt.Fprintf(w, "  (no view URL returned; upload id: %s)\n", reply.ID)
		}
		if reply.Expires != "" {
			fmt.Fprintf(w, "\n⏱  Auto-deletes at %s (14-day retention).\n", reply.Expires)
		} else {
			fmt.Fprintln(w, "\n⏱  Auto-deletes after 14 days.")
		}
		fmt.Fprintln(w, "\nShare this private link with the Nous team — only Nous staff (via Google login) can open it.\n\nPick up the discussion in:\n  GitHub Issues        https://github.com/NousResearch/hermes-agent/issues\n  Nous Portal Support  https://portal.nousresearch.com/help\n  Discord              https://discord.gg/NousResearch")
		return 0
	}
	fmt.Fprintln(w, "Collecting debug summary...\nUploading...")
	url, scheduled, e := debugClient.SharePublic(lines, days)
	if e != nil {
		fmt.Fprintf(c.Stderr, "\nUpload failed: %v\n", e)
		fmt.Fprint(w, "\nRun `hermes debug share --local` to print the report instead.\n\n")
		return 1
	}
	fmt.Fprintf(w, "\nDebug summary uploaded:\n  Report  %s\n", url)
	switch {
	case diagnostics.IsDpaste(url):
		fmt.Fprintf(w, "\n⚠️  1 of 1 upload(s) fell back to dpaste.com: those pastes stay public for %d day(s) and CANNOT be deleted with `hermes debug delete`.\n", days)
	case scheduled:
		fmt.Fprintln(w, "\n⏱  Pastes will auto-delete in 6 hours.\nTo delete now:  hermes debug delete <url>")
	default:
		fmt.Fprintln(w, "\n⚠️  Could not schedule automatic deletion.\nTo delete now:  hermes debug delete <url>")
	}
	fmt.Fprintln(w, "\nShare these links with the Hermes team for support.")
	fmt.Fprintln(w, diagnostics.Catalog.LogsHint)
	return 0
}

func cmdDebugDelete(c *Ctx) int {
	addresses := stringListArg(c, "urls")
	if len(addresses) == 0 {
		fmt.Fprintln(c.Stdout, "Usage: hermes debug delete <url> [<url> ...]\n  Deletes paste.rs pastes uploaded by 'hermes debug share'.")
		return 0
	}
	for _, raw := range addresses {
		address := strings.TrimSpace(raw)
		safe := memoryText(redact.DebugSupportText(address))
		if diagnostics.IsDpaste(address) {
			fmt.Fprintf(c.Stdout, "  ✗ Cannot delete: dpaste.com pastes cannot be deleted (anonymous uploads have no owner token); they expire on their own.  Got: %s\n", safe)
			continue
		}
		if err := debugClient.Delete(address); err != nil {
			if err.Error() == "invalid paste URL" {
				fmt.Fprintf(c.Stdout, "  ✗ Cannot delete: only paste.rs URLs are supported.  Got: %s\n", safe)
			} else {
				fmt.Fprintf(c.Stdout, "  ✗ Could not delete %s: %v\n", safe, err)
			}
		} else {
			fmt.Fprintf(c.Stdout, "  ✓ Deleted: %s\n", safe)
		}
	}
	return 0
}

func slashDebug(c *Ctx, args string) string {
	var b strings.Builder
	local, nous, upload, other := false, false, false, false
	for _, word := range strings.Fields(strings.ToLower(args)) {
		switch word {
		case "local":
			local = true
		case "nous":
			nous = true
		case "upload":
			upload = true
		default:
			other = true
		}
	}
	if !local && (!upload || other) {
		notice, cmd := diagnostics.Catalog.Public, "upload"
		if nous {
			notice, cmd = diagnostics.Catalog.Private, "nous upload"
		}
		fmt.Fprintf(&b, "%s\nNothing was uploaded. Run `/debug %s` to upload, or `/debug local` to view the report without uploading.\n", notice, cmd)
		return b.String()
	}
	copy := *c
	copy.Stdout = &b
	copy.Stderr = &b
	copy.Args = argparse.Namespace{"local": local, "nous": nous && !local, "yes": upload, "lines": 200, "expire": 1}
	cmdDebugShare(&copy)
	return b.String()
}
