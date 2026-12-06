package cli

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pairing"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/pairing.py (v0.23.6) over gateway/pairing.py's PairingStore.
func init() {
	for _, p := range []string{"pairing", "pairing list", "pairing approve", "pairing revoke", "pairing clear-pending"} {
		Register(p, cmdPairing)
	}
}

// ljust is Python f"{s:<n}" (pads by code points, never truncates).
func ljust(s string, n int) string {
	if c := utf8.RuneCountInString(s); c < n {
		return s + strings.Repeat(" ", n-c)
	}
	return s
}

func pyOr(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	if b, ok := v.(bool); ok && !b {
		return ""
	}
	if n, ok := v.(int64); ok && n == 0 {
		return ""
	}
	return pyval.Str(v)
}

func cmdPairing(c *Ctx) int {
	pairing.Out = c.Stdout
	_ = home.EnsureSkeleton() // official main() runs ensure_hermes_home before dispatch
	store, err := pairing.Open()
	if err != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	out := c.Stdout
	var runErr error
	switch strArg(c, "pairing_action") {
	case "list":
		runErr = pairingList(c, store)
	case "approve":
		runErr = pairingApprove(c, store, strArg(c, "platform"), strArg(c, "code"))
	case "revoke":
		platform := strings.ToLower(strings.TrimSpace(strArg(c, "platform")))
		uid := strArg(c, "user_id")
		ok, err := store.Revoke(platform, uid)
		runErr = err
		if err == nil {
			if ok {
				fmt.Fprintf(out, "\n  Revoked access for user %s on %s.\n\n", uid, platform)
			} else {
				fmt.Fprintf(out, "\n  User %s not found in approved list for %s.\n\n", uid, platform)
			}
		}
	case "clear-pending":
		n, err := store.ClearPending()
		runErr = err
		if err == nil {
			if n > 0 {
				fmt.Fprintf(out, "\n  Cleared %d pending pairing request(s).\n\n", n)
			} else {
				fmt.Fprint(out, "\n  No pending requests to clear.\n\n")
			}
		}
	default:
		fmt.Fprintln(out, "Usage: hermes pairing {list|approve|revoke|clear-pending}")
		fmt.Fprintln(out, "Run 'hermes pairing --help' for details.")
	}
	if runErr != nil {
		fmt.Fprintf(c.Stderr, "Error: %v\n", runErr)
		return 1
	}
	return 0
}

func pairingList(c *Ctx, store *pairing.Store) error {
	out := c.Stdout
	pending, err := store.ListPending()
	if err != nil {
		return err
	}
	approved := store.ListApproved()
	if len(pending) == 0 && len(approved) == 0 {
		fmt.Fprintln(out, "No pairing data found. No one has tried to pair yet~")
		return nil
	}
	if len(pending) > 0 {
		fmt.Fprintf(out, "\n  Pending Pairing Requests (%d):\n", len(pending))
		fmt.Fprintf(out, "  %s %s %s %s %s\n", ljust("Platform", 12), ljust("Request ID", 18), ljust("User ID", 20), ljust("Name", 20), "Age")
		fmt.Fprintf(out, "  %s %s %s %s %s\n", ljust("--------", 12), ljust("----------", 18), ljust("-------", 20), ljust("----", 20), "---")
		for _, p := range pending {
			rid := p.RequestID
			if rid == "" {
				rid = "-"
			}
			fmt.Fprintf(out, "  %s %s %s %s %dm ago\n", ljust(p.Platform, 12), ljust(rid, 18),
				ljust(pyval.Str(p.UserID), 20), ljust(pyOr(p.UserName), 20), p.AgeMinutes)
		}
		fmt.Fprintln(out, "\n  Approve with: hermes pairing approve <platform> <request-id>")
		fmt.Fprintln(out, "  The code the bot DM'd the user also works if they relay it.")
	} else {
		fmt.Fprintln(out, "\n  No pending pairing requests.")
	}
	if len(approved) > 0 {
		fmt.Fprintf(out, "\n  Approved Users (%d):\n", len(approved))
		fmt.Fprintf(out, "  %s %s %s\n", ljust("Platform", 12), ljust("User ID", 20), ljust("Name", 20))
		fmt.Fprintf(out, "  %s %s %s\n", ljust("--------", 12), ljust("-------", 20), ljust("----", 20))
		for _, a := range approved {
			fmt.Fprintf(out, "  %s %s %s\n", ljust(a.Platform, 12), ljust(pyval.Str(a.UserID), 20), ljust(pyOr(a.UserName), 20))
		}
	} else {
		fmt.Fprintln(out, "\n  No approved users.")
	}
	fmt.Fprintln(out)
	return nil
}

func pairingApprove(c *Ctx, store *pairing.Store, platform, code string) error {
	out := c.Stdout
	platform = strings.ToLower(strings.TrimSpace(platform))
	code = strings.TrimSpace(code)
	var res *pairing.Result
	var err error
	if pairing.LooksLikeRequestID(code) {
		res, err = store.ApproveRequest(platform, code)
	} else {
		res, err = store.ApproveCode(platform, strings.ToUpper(code))
	}
	if err != nil {
		return err
	}
	switch {
	case res != nil:
		uid, name := pyval.Str(res.UserID), pyOr(res.UserName)
		display := uid
		if name != "" {
			display = fmt.Sprintf("%s (%s)", name, uid)
		}
		fmt.Fprintf(out, "\n  Approved! User %s on %s can now use the bot~\n", display, platform)
		fmt.Fprint(out, "  They'll be recognized automatically on their next message.\n\n")
	case store.IsLockedOut(platform):
		secs := int64(store.LockoutUntil(platform) - pairing.Now())
		if secs < 0 {
			secs = 0
		}
		fmt.Fprintf(out, "\n  Platform '%s' is locked out after too many failed approval attempts.\n", platform)
		fmt.Fprintf(out, "  Lockout clears in ~%d minute(s).\n", secs/60)
		fmt.Fprintf(out, "  To reset sooner, delete the '_lockout:%s' entry from ~/.hermes/platforms/pairing/_rate_limits.json\n\n", platform)
	default:
		fmt.Fprintf(out, "\n  Pairing request or code '%s' not found or expired for platform '%s'.\n", code, platform)
		fmt.Fprint(out, "  Run 'hermes pairing list' to see pending requests.\n\n")
	}
	return nil
}
