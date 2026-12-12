package tools

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The server guard is separate from approvals. A name in a file path,
// package install or report must not turn a bounded task into a daemon.
var (
	serverNames      = regexp.MustCompile(`(?i)\b(?:(?:npm|pnpm|yarn|bun)\s+(?:run\s+)?(?:dev|start|serve|watch)\b|docker\s+compose\s+up\b|next\s+dev\b|vite(?:\s|$)|nodemon\b|uvicorn\b|gunicorn\b|python3?\s+-m\s+http\.server\b)`)
	serverSeparators = regexp.MustCompile(`[;&|\n]+`)
	serverFD         = regexp.MustCompile(`\d*[<>]&(?:\d+|-)?|&>>?`)
	serverNull       = regexp.MustCompile(`\d*>>?\s*/dev/null(?:$|[\s)}])`)
	serverEnv        = regexp.MustCompile(`^[A-Za-z_]\w*=`)
	serverDuration   = regexp.MustCompile(`^\d+(?:\.\d+)?[smhd]?$`)
	serverPython     = regexp.MustCompile(`^(?:python[\d.]*|py)$`)
	gatewayAmp       = regexp.MustCompile(`(?i)\bhermes\s+.*\bgateway\s+run\b`)
)

func wordIn(word, options string) bool {
	return word != "" && strings.Contains(" "+options+" ", " "+word+" ")
}
func serverFlag(args []string, short, long string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "--") {
			name, _, _ := strings.Cut(a, "=")
			if wordIn(name, long) {
				return true
			}
		} else if strings.HasPrefix(a, "-") && strings.ContainsAny(a, short) {
			return true
		}
	}
	return false
}

func serverWord(tokens []string) (string, []string) {
	for len(tokens) > 0 {
		word := strings.ToLower(strings.TrimLeft(tokens[0], "({"))
		tokens = tokens[1:]
		for _, prefix := range []string{"/bin/", "/sbin/", "/usr/bin/", "/usr/sbin/", "/usr/local/bin/", "/opt/homebrew/bin/"} {
			if strings.HasPrefix(word, prefix) && !strings.Contains(word, "..") {
				word = filepath.Base(word)
				break
			}
		}
		switch {
		case word == "" || wordIn(word, "time then do else elif if while until ! env") || serverEnv.MatchString(word):
			continue
		case word == "timeout" && len(tokens) > 0 && serverDuration.MatchString(tokens[0]):
			tokens = tokens[1:]
		case word == "sudo":
			for len(tokens) > 0 && strings.HasPrefix(tokens[0], "-") {
				if wordIn(tokens[0], "-u -g") && len(tokens) >= 2 {
					tokens = tokens[2:]
				} else if wordIn(tokens[0], "-E -H -n -k -S -b") {
					tokens = tokens[1:]
				} else {
					return word, nil
				}
			}
		default:
			return word, tokens
		}
	}
	return "", nil
}

func gitDataCommand(args []string) bool {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if args[0] == "-C" && len(args) >= 2 {
			args = args[2:]
			continue
		}
		if !wordIn(args[0], "--no-pager -P -p --paginate --bare --no-replace-objects --literal-pathspecs") {
			return false
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return true
	}
	switch args[0] {
	case "bisect", "difftool", "mergetool", "filter-branch":
		return false
	case "submodule":
		return !slices.Contains(args, "foreach")
	case "rebase":
		return !serverFlag(args, "x", "--exec") && !slices.ContainsFunc(args, func(s string) bool { return strings.HasPrefix(s, "--exec") })
	case "grep":
		return !slices.ContainsFunc(args, func(s string) bool {
			return strings.HasPrefix(s, "-O") || strings.HasPrefix(s, "--open-files-in-pager")
		})
	}
	return true
}

func serverDataCommand(word string, args []string) bool {
	if word == "uv" && len(args) > 0 && args[0] == "pip" {
		word, args = "pip", args[1:]
	}
	if serverPython.MatchString(filepath.Base(word)) && len(args) >= 2 && args[0] == "-m" && args[1] == "pip" {
		word, args = "pip", args[2:]
	}
	if wordIn(word, "npm pnpm yarn bun pip pip3 uv poetry pdm pipx brew apt apt-get apk dnf conda cargo gem") {
		for len(args) > 0 && wordIn(args[0], "-q --quiet -y --yes -g --global -v --verbose --no-cache --no-cache-dir --no-input --disable-pip-version-check") {
			args = args[1:]
		}
		return len(args) > 0 && wordIn(args[0], "install i add update up upgrade remove rm uninstall ls list view info show why outdated audit ci pkg search freeze download sync lock")
	}
	switch word {
	case "command":
		return len(args) > 0 && wordIn(args[0], "-v -V")
	case "find":
		return !slices.ContainsFunc(args, func(s string) bool { return wordIn(s, "-exec -execdir -ok -okdir") })
	case "tail":
		return !serverFlag(args, "fF", "") && !slices.ContainsFunc(args, func(s string) bool { return strings.HasPrefix(s, "--f") })
	case "git":
		return gitDataCommand(args)
	case "fd":
		return !serverFlag(args, "xX", "--exec --exec-batch")
	case "rg":
		return !serverFlag(args, "", "--pre --hostname-bin")
	case "ag":
		return !serverFlag(args, "", "--pager")
	case "sort":
		return !serverFlag(args, "", "--compress-program")
	case "tar":
		return !slices.Contains(args, "-I") && !serverFlag(args, "", "--to-command --checkpoint-action --use-compress-program")
	}
	return wordIn(word, "echo printf cat ls ll dir type grep egrep fgrep ack head wc stat du df file which whereis whence rm rmdir mkdir cp mv ln touch chmod chown cd pushd test [ sed awk uniq cut tr jq yq tree basename dirname realpath readlink diff cmp zip unzip tee locate pgrep ps lsof curl wget export unset column nl base64 xxd od fold paste tac rev comm md5sum sha256sum shasum true false done fi esac")
}

func followsLogs(words []string) bool {
	seen := map[string]bool{}
	for i, t := range words {
		name := strings.ToLower(filepath.Base(strings.TrimLeft(t, "({")))
		if !wordIn(name, "tail docker docker-compose podman nerdctl kubectl oc journalctl") || seen[name] {
			continue
		}
		seen[name] = true
		args := slices.Clone(words[i+1:])
		for i, a := range args {
			if cut := strings.IndexAny(a, ">)}"); cut >= 0 {
				args[i] = a[:cut]
			}
		}
		if name == "tail" {
			if !serverDataCommand(name, args) {
				return true
			}
			continue
		}
		if name != "journalctl" {
			index := slices.Index(args, "logs")
			if index < 0 {
				continue
			}
			args = args[index+1:]
		}
		if serverFlag(args, "f", "--follow") {
			return true
		}
	}
	return false
}

func boundedServer(word string, args, tokens []string) bool {
	if filepath.Base(word) == "gunicorn" {
		return slices.Contains(args, "--check-config")
	}
	for i, t := range tokens {
		if filepath.Base(strings.ReplaceAll(t, "\\", "/")) == "vite" && i+1 < len(tokens) && wordIn(tokens[i+1], "build optimize") {
			return !serverFlag(tokens, "w", "--watch")
		}
		if !strings.HasPrefix(t, "-") && !serverEnv.MatchString(t) && !wordIn(t, "npx bunx pnpx npm pnpm yarn bun exec dlx x") {
			break
		}
	}
	return false
}

func composeArgs(args []string) []string {
	if idx := slices.Index(args, "--"); idx >= 0 {
		args = args[:idx]
	}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if wordIn(args[0], "-f --file -p --project-name --project-directory --profile --env-file") && len(args) >= 2 {
			args = args[2:]
		} else {
			args = args[1:]
		}
	}
	return args
}

// Walk right to left once. A data command can still launch its argument
// via a pipe to an interpreter or a file that a later segment executes.
func startsLongLivedServer(command string) bool {
	if !serverNames.MatchString(command) {
		return false
	}
	command = serverFD.ReplaceAllStringFunc(command, func(s string) string {
		if strings.HasPrefix(s, "&>") || strings.HasSuffix(s, "&") {
			return " > "
		}
		return " "
	})
	parts := serverSeparators.Split(command, -1)
	if len(parts) > 2000 {
		return true
	}
	seps := serverSeparators.FindAllString(command, -1)
	harmless, runner, writes := true, false, false
	for i := len(parts) - 1; i >= 0; i-- {
		part := parts[i]
		if followsLogs(strings.Fields(part)) {
			return true
		}
		body := strings.TrimRight(part, ")} \t\r")
		words := strings.Fields(body)
		word, args := serverWord(words)
		parseOK := !strings.Contains(part, "$(") && !strings.ContainsAny(part, "\x60") && !strings.Contains(part, "<(") && !strings.Contains(part, ">(") && strings.Count(body, ")") <= strings.Count(body, "(")
		data := parseOK && serverDataCommand(word, args)
		pipe := i < len(seps) && strings.Contains(seps[i], "|") && !strings.Contains(seps[i], "||")
		writes = pipe && writes || strings.Contains(serverNull.ReplaceAllString(part, " "), ">") || word == "tee"
		prompt := word == "sleep" && len(args) > 0 && !slices.ContainsFunc(args, func(a string) bool { return !serverDuration.MatchString(a) })
		detached := false
		if word == "docker" && len(args) > 0 {
			compose := args[0] == "compose"
			if compose {
				args = args[1:]
			}
			own := composeArgs(args)
			if len(own) > 0 {
				prompt = wordIn(own[0], "ps port config images version ls inspect")
				detached = compose && own[0] == "up" && (slices.Contains(own, "-d") || slices.Contains(own, "--detach"))
			}
		}
		if serverNames.MatchString(part) {
			excused := parseOK && (boundedServer(word, args, words) || detached && harmless || data && !(pipe && runner) && (!writes || harmless))
			if !excused {
				return true
			}
		}
		harmless = harmless && (strings.TrimSpace(part) == "" || data || parseOK && prompt)
		runner = !data || pipe && runner
	}
	return false
}

// All ways to send a shell command share the same non-interactive floor.
func terminalFloor(command string, env Env) string {
	if HardlineScanIncomplete(command) {
		why := "no human is present to review it"
		if env.YoloEnabled() {
			why = "approvals are bypassed (--yolo, /yolo or approvals.mode: off)"
		}
		return "BLOCKED: this command is too long or complex for the approval guard to read to the end, so only a human may approve it, and " + why + ". Split it into smaller commands the guard can read, or ask the user to run it themselves. Do not run it from a file to get around this check."
	}
	if blocked, desc := CheckSudoStdinGuard(command); blocked {
		return "BLOCKED: " + desc + ". Do not pipe passwords to 'sudo -S' — this is a brute-force attack vector. Set SUDO_PASSWORD in your .env file if the agent needs passwordless sudo, or run the sudo command manually in your own terminal."
	}
	return ""
}
