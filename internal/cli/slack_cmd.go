package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/slackmanifest"
)

func init() {
	Register("slack", cmdSlack)
	Register("slack manifest", cmdSlack)
}

func cmdSlack(c *Ctx) int {
	sub := strArg(c, "slack_command")
	if sub == "" {
		fmt.Fprint(c.Stderr, "usage: hermes slack <subcommand>\n"+
			"\n"+
			"subcommands:\n"+
			"  manifest   Generate a Slack app manifest with every gateway\n"+
			"             command registered as a native slash\n"+
			"\n"+
			"Run `hermes slack manifest -h` for details.\n")
		return 1
	}
	if sub != "manifest" {
		fmt.Fprintf(c.Stderr, "Unknown slack subcommand: %s\n", sub)
		return 1
	}
	return slackManifestCommand(c)
}

func slackManifestCommand(c *Ctx) int {
	fail := func(msg string) int {
		fmt.Fprintf(c.Stderr, "hermes slack manifest: %s\n", msg)
		return 2
	}

	name := strArg(c, "name")
	if name == "" {
		name = "Hermes"
	}
	description := strArg(c, "description")
	if description == "" {
		description = "Your Hermes agent on Slack"
	}

	var longDescription *string
	longText := strArg(c, "long_description")
	longFile := strArg(c, "long_description_file")
	slashesOnly := boolArg(c, "slashes_only")

	// Detect presence: argparse may omit unset optionals; check Args keys / nil.
	hasLongText := false
	hasLongFile := false
	if v, ok := c.Args["long_description"]; ok && v != nil {
		if s, ok := v.(string); ok {
			longText = s
			hasLongText = true
		}
	}
	if v, ok := c.Args["long_description_file"]; ok && v != nil {
		if s, ok := v.(string); ok {
			longFile = s
			hasLongFile = true
		}
	}

	if slashesOnly && (hasLongText || hasLongFile) {
		return fail("long description options cannot be used with --slashes-only")
	}
	if hasLongFile {
		text, err := slackmanifest.ReadLongDescriptionFile(longFile)
		if err != nil {
			return fail(fmt.Sprintf("cannot read long description from %s: %s",
				longFile, slackmanifest.PyOSError(slackmanifest.ExpandWriteTarget(longFile), err)))
		}
		longDescription = &text
	} else if hasLongText {
		longDescription = &longText
	}
	if longDescription != nil {
		n := utf8.RuneCountInString(*longDescription)
		// Official uses len() which for str is code points in Python 3 — same as RuneCount for our fixtures.
		// Actually Python len("é") is 1; but also len of ASCII. Use rune count.
		// Wait: Python len counts Unicode code points; for "x"*4001 it's 4001. Good.
		// For mixed: LONG+"é" — Python len is 176. utf8.RuneCount matches.
		if n < slackmanifest.LongDescMin {
			return fail(fmt.Sprintf("long description must be at least %d characters (got %d)",
				slackmanifest.LongDescMin, n))
		}
		if n > slackmanifest.LongDescMax {
			return fail(fmt.Sprintf("long description must be at most %d characters (got %d)",
				slackmanifest.LongDescMax, n))
		}
	}

	messaging := "assistant"
	if boolArg(c, "agent_view") {
		messaging = "agent"
	} else if boolArg(c, "no_assistant") {
		messaging = "none"
	}

	var manifest any
	if slashesOnly {
		manifest = slackmanifest.AppManifestSlashesOnly()
	} else {
		m, err := slackmanifest.BuildFullManifest(name, description, messaging, longDescription)
		if err != nil {
			return fail(err.Error())
		}
		manifest = m
	}
	payload := slackmanifest.DumpIndent2(manifest)

	writeVal, hasWrite := c.Args["write"]
	if !hasWrite || writeVal == nil {
		fmt.Fprint(c.Stdout, payload)
		return 0
	}

	var target string
	switch w := writeVal.(type) {
	case bool:
		if !w {
			fmt.Fprint(c.Stdout, payload)
			return 0
		}
		target = slackmanifest.DefaultWritePath()
	case string:
		target = slackmanifest.ExpandWriteTarget(w)
	default:
		fmt.Fprint(c.Stdout, payload)
		return 0
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fail(err.Error())
	}
	if err := os.WriteFile(target, []byte(payload), 0o644); err != nil {
		return fail(err.Error())
	}
	fmt.Fprintf(c.Stderr, "Slack manifest written to: %s\n", target)
	fmt.Fprintf(c.Stderr, "\nNext steps:\n"+
		"  1. Open https://api.slack.com/apps and pick your Hermes app\n"+
		"     (or create a new one: Create New App → From an app manifest).\n"+
		"  2. Features → App Manifest → paste the contents of\n"+
		"     %s\n"+
		"  3. Save; Slack will prompt to reinstall the app if scopes or\n"+
		"     slash commands changed.\n"+
		"  4. Make sure Socket Mode is enabled and you have a bot token\n"+
		"     (xoxb-...) and app token (xapp-...) configured via\n"+
		"     `hermes setup`.\n\n", target)
	return 0
}
