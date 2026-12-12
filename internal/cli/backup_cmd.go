package cli

import (
	"github.com/syntrofic/hermes-agent-go/internal/backup"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func init() {
	Register("backup", cmdBackup)
	Register("import", cmdImport)
}

func backupOptions(c *Ctx) backup.Options {
	return backup.Options{Home: home.Dir(), Display: home.Display(), UserHome: userHome(), In: c.Stdin, Out: c.Stdout}
}

func cmdBackup(c *Ctx) int {
	opts := backupOptions(c)
	if boolArg(c, "quick") {
		opts.Label = strArg(c, "label")
		return opts.Quick()
	}
	opts.Home = home.DefaultRoot()
	opts.Output = expandUser(strArg(c, "output"))
	opts.Keep = intArg(c, "keep", 3)
	return opts.Full()
}

func cmdImport(c *Ctx) int {
	opts := backupOptions(c)
	opts.Force = boolArg(c, "force")
	opts.KeepHost = boolArg(c, "keep_host")
	opts.MessagingOff = boolArg(c, "messaging_off")
	return opts.Import(expandUser(strArg(c, "zipfile")))
}
