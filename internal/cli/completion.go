package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
)

// Port of hermes_cli/completion.py: scripts are generated from the parser tree.

type compNode struct {
	flags []string
	subs  map[string]*compNode
	help  string
}

func compWalk(p *argparse.Parser) *compNode {
	n := &compNode{subs: map[string]*compNode{}}
	for _, a := range p.Actions {
		if a.Kind == "_SubParsersAction" {
			for _, ch := range a.ChoicesHelp {
				sp := a.Subparser(ch.Name)
				if _, dup := n.subs[ch.Name]; dup || sp == nil {
					continue
				}
				c := compWalk(sp)
				switch {
				case ch.Help.Suppress:
					c.help = argparse.SuppressStr
				case ch.Help.Set:
					c.help = ch.Help.S
				}
				n.subs[ch.Name] = c
			}
		} else if len(a.OptionStrings) > 0 {
			for _, o := range a.OptionStrings {
				if strings.HasPrefix(o, "-") {
					n.flags = append(n.flags, o)
				}
			}
		}
	}
	return n
}

func compClean(text string) string {
	text = strings.NewReplacer("'", "", "\"", "", "\\", "").Replace(text)
	r := []rune(text)
	if len(r) > 60 {
		r = r[:60]
	}
	return string(r)
}

var profileNameActions = []string{"use", "delete", "show", "alias", "rename", "export"}

func sortedKeys(m map[string]*compNode) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func genBash(root *argparse.Parser) string {
	top := compWalk(root)
	keys := sortedKeys(top.subs)
	topCmds := strings.Join(keys, " ")
	var cases []string
	for _, cmd := range keys {
		info := top.subs[cmd]
		if cmd == "profile" && len(info.subs) > 0 {
			subcmds := strings.Join(sortedKeys(info.subs), " ")
			cases = append(cases, "        profile)\n"+
				"            case \"$prev\" in\n"+
				"                profile)\n"+
				"                    COMPREPLY=($(compgen -W \""+subcmds+"\" -- \"$cur\"))\n"+
				"                    return\n"+
				"                    ;;\n"+
				"                "+strings.Join(profileNameActions, "|")+")\n"+
				"                    COMPREPLY=($(compgen -W \"$(_hermes_profiles)\" -- \"$cur\"))\n"+
				"                    return\n"+
				"                    ;;\n"+
				"            esac\n"+
				"            ;;")
		} else if len(info.subs) > 0 || len(info.flags) > 0 {
			var words string
			if len(info.subs) > 0 {
				words = strings.Join(sortedKeys(info.subs), " ")
			} else {
				words = strings.Join(info.flags, " ")
			}
			cases = append(cases, "        "+cmd+")\n"+
				"            COMPREPLY=($(compgen -W \""+words+"\" -- \"$cur\"))\n"+
				"            return\n"+
				"            ;;")
		}
	}
	return `# Hermes Agent bash completion
# Add to ~/.bashrc:
#   eval "$(hermes completion bash)"

_hermes_profiles() {
    local profiles_dir="$HOME/.hermes/profiles"
    local profiles="default"
    if [ -d "$profiles_dir" ]; then
        for f in "$profiles_dir"/*/; do
            [ -d "$f" ] && profiles="$profiles $(basename "$f")"
        done
    fi
    echo "$profiles"
}

_hermes_completion() {
    local cur prev
    COMPREPLY=()
    cur="${COMP_WORDS[COMP_CWORD]}"
    prev="${COMP_WORDS[COMP_CWORD-1]}"

    # Complete profile names after -p / --profile
    if [[ "$prev" == "-p" || "$prev" == "--profile" ]]; then
        COMPREPLY=($(compgen -W "$(_hermes_profiles)" -- "$cur"))
        return
    fi

    if [[ $COMP_CWORD -ge 2 ]]; then
        case "${COMP_WORDS[1]}" in
` + strings.Join(cases, "\n") + `
        esac
    fi

    if [[ $COMP_CWORD -eq 1 ]]; then
        COMPREPLY=($(compgen -W "` + topCmds + `" -- "$cur"))
    fi
}

complete -F _hermes_completion hermes
`
}

func zshDescribeLines(subs map[string]*compNode, indent string) string {
	var out []string
	for _, k := range sortedKeys(subs) {
		out = append(out, fmt.Sprintf("%s'%s:%s'", indent, k, compClean(subs[k].help)))
	}
	return strings.Join(out, "\n")
}

func genZsh(root *argparse.Parser) string {
	top := compWalk(root)
	keys := sortedKeys(top.subs)
	topCmdsStr := zshDescribeLines(top.subs, strings.Repeat(" ", 16))
	var subCases []string
	for _, cmd := range keys {
		info := top.subs[cmd]
		if len(info.subs) == 0 {
			continue
		}
		if cmd == "profile" {
			subStr := zshDescribeLines(info.subs, strings.Repeat(" ", 24))
			subCases = append(subCases, "                profile)\n"+
				"                    case ${line[2]} in\n"+
				"                        "+strings.Join(profileNameActions, "|")+")\n"+
				"                            _hermes_profiles\n"+
				"                            ;;\n"+
				"                        *)\n"+
				"                            local -a profile_cmds\n"+
				"                            profile_cmds=(\n"+
				subStr+"\n"+
				"                            )\n"+
				"                            _describe 'profile command' profile_cmds\n"+
				"                            ;;\n"+
				"                    esac\n"+
				"                    ;;")
		} else {
			subStr := zshDescribeLines(info.subs, strings.Repeat(" ", 20))
			safe := strings.ReplaceAll(cmd, "-", "_")
			subCases = append(subCases, "                "+cmd+")\n"+
				"                    local -a "+safe+"_cmds\n"+
				"                    "+safe+"_cmds=(\n"+
				subStr+"\n"+
				"                    )\n"+
				"                    _describe '"+cmd+" command' "+safe+"_cmds\n"+
				"                    ;;")
		}
	}
	return `#compdef hermes
# Hermes Agent zsh completion
# Add to ~/.zshrc:
#   eval "$(hermes completion zsh)"

_hermes_profiles() {
    local -a profiles
    profiles=(default)
    if [[ -d "$HOME/.hermes/profiles" ]]; then
        profiles+=($HOME/.hermes/profiles/*(N/:t))
    fi
    _describe 'profile' profiles
}

_hermes() {
    local context state line
    typeset -A opt_args

    _arguments -C \
        '(-)'{-h,--help}'[Show help and exit]' \
        '(-)'{-V,--version}'[Show version and exit]' \
        '(-)'{-p,--profile}'[Profile name]:profile:_hermes_profiles' \
        '1:command:->commands' \
        '*::arg:->args'

    case $state in
        commands)
            local -a subcmds
            subcmds=(
` + topCmdsStr + `
            )
            _describe 'hermes command' subcmds
            ;;
        args)
            case ${line[1]} in
` + strings.Join(subCases, "\n") + `
            esac
            ;;
    esac
}

compdef _hermes hermes
`
}

func genFish(root *argparse.Parser) string {
	top := compWalk(root)
	keys := sortedKeys(top.subs)
	topCmdsStr := strings.Join(keys, " ")
	lines := []string{
		"# Hermes Agent fish completion",
		"# Add to your config:",
		"#   hermes completion fish | source",
		"",
		"# Helper: list available profiles",
		"function __hermes_profiles",
		"    echo default",
		"    if test -d $HOME/.hermes/profiles",
		"        for d in $HOME/.hermes/profiles/*/",
		"            basename $d",
		"        end",
		"    end",
		"end",
		"",
		"# Disable file completion by default",
		"complete -c hermes -f",
		"",
		"# Complete profile names after -p / --profile",
		"complete -c hermes -f -s p -l profile -d 'Profile name' -xa '(__hermes_profiles)'",
		"",
		"# Top-level subcommands",
	}
	for _, cmd := range keys {
		lines = append(lines, fmt.Sprintf("complete -c hermes -f -n 'not __fish_seen_subcommand_from %s' -a %s -d '%s'", topCmdsStr, cmd, compClean(top.subs[cmd].help)))
	}
	lines = append(lines, "", "# Subcommand completions")
	for _, cmd := range keys {
		info := top.subs[cmd]
		if len(info.subs) == 0 {
			continue
		}
		lines = append(lines, "# "+cmd)
		for _, sc := range sortedKeys(info.subs) {
			lines = append(lines, fmt.Sprintf("complete -c hermes -f -n '__fish_seen_subcommand_from %s' -a %s -d '%s'", cmd, sc, compClean(info.subs[sc].help)))
		}
		if cmd == "profile" {
			acts := append([]string(nil), profileNameActions...)
			sort.Strings(acts)
			for _, a := range acts {
				lines = append(lines, fmt.Sprintf("complete -c hermes -f -n '__fish_seen_subcommand_from %s; and __fish_seen_subcommand_from profile' -a '(__hermes_profiles)' -d 'Profile name'", a))
			}
		}
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func init() {
	Register("completion", func(c *Ctx) int {
		root, err := Root()
		if err != nil {
			fmt.Fprintln(c.Stderr, err)
			return 1
		}
		shell, _ := c.Args["shell"].(string)
		var s string
		switch shell {
		case "zsh":
			s = genZsh(root)
		case "fish":
			s = genFish(root)
		default:
			s = genBash(root)
		}
		fmt.Fprintln(c.Stdout, s) // print() adds a trailing newline
		return 0
	})
}
