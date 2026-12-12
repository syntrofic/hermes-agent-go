package cli

import "fmt"

func init() {
	Register("login", cmdLogin)
	Register("logout", cmdAuthLogout)
}

// Upstream keeps this hidden parser so older scripts receive a migration
// notice. Do not start a new login, even if the old provider flag was set.
func cmdLogin(c *Ctx) int {
	fmt.Fprintln(c.Stdout, "The 'hermes login' command has been removed.\nUse 'hermes auth' to manage credentials,\n'hermes model' to select a provider, or 'hermes setup' for full setup.")
	return 0
}
