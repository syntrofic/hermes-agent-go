package cli

// Official hooks revoke positional dest is "command", which overwrites the root
// subparsers dest of the same name. commandPath then cannot recover "hooks …"
// and Run falls through to handlers[""]. Dispatch revoke (and aliases) here.
func init() {
	prev := handlers[""]
	handlers[""] = func(c *Ctx) int {
		switch strArg(c, "hooks_action") {
		case "revoke", "remove", "rm":
			return cmdHooksRevoke(c)
		case "list", "ls":
			return cmdHooksList(c)
		case "test":
			return cmdHooksTest(c)
		case "doctor":
			return cmdHooksDoctor(c)
		case "hooks":
			// unreachable: hooks_action is the child name, not "hooks"
		}
		if a := strArg(c, "hooks_action"); a != "" {
			// Unknown hooks child — keep exit-70 shape with a recovered path.
			return notImplemented(c, "hooks "+a)
		}
		return prev(c)
	}
}
