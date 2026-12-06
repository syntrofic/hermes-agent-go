package cli

import (
	"fmt"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

func init() {
	Register("profile create", withStartupHome(cmdProfileCreate))
}

// cmdProfileCreate is hermes_cli.profile_cmd._profile_create (local path; gateway route is lane 06).
func cmdProfileCreate(c *Ctx) int {
	name := strArg(c, "profile_name")
	clone := boolArg(c, "clone")
	cloneAll := boolArg(c, "clone_all")
	noAlias := boolArg(c, "no_alias")
	cloneFrom := optStr(c, "clone_from")
	cloneChannels := boolArg(c, "clone_channels")
	syncImports := boolArg(c, "sync_imports")
	noSkills := boolArg(c, "no_skills")
	noCredentials := boolArg(c, "no_credentials")
	isolatedAuth := boolArg(c, "isolated_auth")
	description := strArg(c, "description")

	cloneConfig := clone || cloneFrom != nil
	req := profile.Request{
		Name:              name,
		CloneFrom:         cloneFrom,
		CloneAll:          cloneAll,
		CloneConfig:       cloneConfig,
		CloneChannels:     cloneChannels,
		NoSkills:          noSkills,
		SyncImports:       syncImports,
		Description:       description,
		Alias:             !noAlias,
		Quiet:             false,
		MirrorCredentials: !noCredentials,
		ShareAuth:         !isolatedAuth,
	}

	if err := profile.RefuseCreateArgs(req, noCredentials); err != nil {
		stream := c.Stdout
		if noCredentials && (cloneConfig || cloneAll) {
			stream = c.Stderr
		}
		fmt.Fprintf(stream, "Error: %s\n", err.Error())
		return 1
	}

	res, err := profile.Provision(req)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err.Error())
		return 1
	}
	// Absolute path like pathlib.Path for oracle HOME scrubbing.
	if abs, e := filepath.Abs(res.Path); e == nil {
		res.Path = abs
	}
	made := profile.ReceiptOf(req, res)
	profile.PrintReceipt(c.Stdout, name, req, made, noAlias, isolatedAuth, noCredentials)
	return 0
}
