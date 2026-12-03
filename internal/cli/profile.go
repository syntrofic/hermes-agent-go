package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func topLevelValueFlagSets(root *argparse.Parser) (required, optional map[string]bool) {
	required, optional = map[string]bool{}, map[string]bool{}
	for _, a := range root.Actions {
		if len(a.OptionStrings) == 0 || a.Nargs.Kind == "none" || a.Nargs.Kind == "0" {
			// nargs 0 / store_true
			if a.Nargs.Kind == "none" || (a.Nargs.Kind == "int" && a.Nargs.N == 0) {
				continue
			}
			if len(a.OptionStrings) == 0 {
				continue
			}
		}
		if len(a.OptionStrings) == 0 {
			continue
		}
		// argparse: action.nargs == 0 is store_true (None in our dump might mean default 1 for options?)
		target := required
		if a.Nargs.Kind == "?" {
			target = optional
		}
		// Options with nargs none and store_true should be skipped. Kind "none" is argparse None,
		// which for optional arguments means "consume one value" unless the action is store_true
		// (nargs=0). Our dump uses Kind "none" for the default. Check Const / Kind.
		if a.Kind == "_StoreTrueAction" || a.Kind == "_StoreFalseAction" || a.Kind == "_HelpAction" || a.Kind == "version" || a.Kind == "_VersionAction" {
			continue
		}
		if a.Nargs.Kind == "none" && (a.Kind == "_StoreTrueAction" || a.Kind == "_StoreFalseAction") {
			continue
		}
		if a.Nargs.Kind == "int" && a.Nargs.N == 0 {
			continue
		}
		for _, o := range a.OptionStrings {
			target[o] = true
		}
	}
	return required, optional
}

func insideMCPAddArgs(argv []string, index int) bool {
	mcp := -1
	for i := 0; i < index; i++ {
		if argv[i] == "mcp" {
			mcp = i
			break
		}
	}
	if mcp < 0 {
		return false
	}
	for i := mcp + 1; i < index; i++ {
		if argv[i] == "add" {
			return true
		}
	}
	return false
}

func looksLikeOptionValue(v string) bool {
	return strings.HasPrefix(v, "-") || strings.Contains(v, ":")
}

// ScanProfileFlag is hermes_cli._parser.scan_profile_flag.
// On an invalid name before a subcommand, returns err with a CLIError-shaped message and code 2.
func ScanProfileFlag(argv []string, root *argparse.Parser) (name string, consume, index int, err error) {
	required, optional := topLevelValueFlagSets(root)
	i := 0
	saw := false
	for i < len(argv) {
		arg := argv[i]
		if arg == "--" || (arg == "--args" && insideMCPAddArgs(argv, i)) {
			break
		}
		if (arg == "--profile" || arg == "-p") && i+1 < len(argv) {
			raw := argv[i+1]
			value := strings.ToLower(strings.TrimSpace(raw)) // casefold ≈ ToLower for profile ids
			if home.ProfileIDRe.MatchString(value) {
				return value, 2, i, nil
			}
			if !saw && !looksLikeOptionValue(raw) {
				return "", 0, 0, &configExit{code: 2, stderr: "Error: " + home.InvalidProfileNameError(raw) + "\nRun `hermes profile list` to see your profiles.\n"}
			}
			break
		}
		if strings.HasPrefix(arg, "--profile=") {
			return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(arg, "--profile="))), 1, i, nil
		}
		takes := !strings.Contains(arg, "=") && i+1 < len(argv) && (required[arg] || (optional[arg] && !strings.HasPrefix(argv[i+1], "-")))
		if !takes && !strings.HasPrefix(arg, "-") {
			saw = true
		}
		if takes {
			i += 2
		} else {
			i++
		}
	}
	return "", 0, 0, nil
}

type configExit struct {
	code           int
	stdout, stderr string
}

func (e *configExit) Error() string { return e.stderr }

// ApplyProfileOverride is main._apply_profile_override. It may Setenv HERMES_HOME
// and returns the argv with -p/--profile stripped.
func ApplyProfileOverride(argv []string, root *argparse.Parser) (out []string, err error) {
	name, consume, index, err := ScanProfileFlag(argv, root)
	if err != nil {
		return nil, err
	}
	fromSticky := false
	envHome := os.Getenv("HERMES_HOME")
	if name == "" && envHome != "" && home.IsProfileShaped(envHome) {
		return argv, nil
	}
	if name == "" {
		// Skip sticky when this looks like a gateway supervisor / desktop ssh backend? deferred.
		active := home.ReadActiveProfile(home.DefaultRoot())
		if active != "" && active != "default" {
			name = active
			fromSticky = true
		}
	}
	if name == "" {
		return argv, nil
	}
	dir, e := home.ResolveProfileEnv(name)
	if e != nil {
		msg := e.Error()
		if fromSticky {
			msg = fmt.Sprintf("Saved profile '%s' no longer exists. Switch back with: hermes profile use default", name)
		}
		return nil, &configExit{code: 1, stderr: "Error: " + msg + "\n"}
	}
	_ = os.Setenv("HERMES_HOME", dir)
	if consume > 0 && index >= 0 {
		out = append([]string{}, argv[:index]...)
		out = append(out, argv[index+consume:]...)
		return out, nil
	}
	return argv, nil
}
