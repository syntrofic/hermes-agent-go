package tools

import (
	"regexp"
	"strings"
)

// Conservative official-inspired detector. Missing a hardline would loosen
// official restrictions, so this slice fails closed on listed hardlines and a
// broad dangerous set. YOLO never bypasses hardline. The full official parser
// (wrappers, quote-aware walk, budget, Windows hardline) is deferred.

type commandVerdict struct {
	Hardline  bool
	Dangerous bool
	Desc      string
}

var (
	cmdSplitRe = regexp.MustCompile("(?:&&|\\|\\||[;&|\\n]|`|\\$\\()")

	hardlineRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])rm\s+(-[a-zA-Z]*r[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*r[a-zA-Z]*)\s+(--\s+)?(/+|/\*|\\/root\\/\*|~(?:/|$)|\$\{?HOME\}?|/root(?:/|$)|/\.\.?(/|$))`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])rm\s+(-[a-zA-Z]*r[a-zA-Z]*f[a-zA-Z]*|-[a-zA-Z]*f[a-zA-Z]*r[a-zA-Z]*)\s+(--\s+)?["']/(["']|$|\s|\*)`),
		regexp.MustCompile(`(?i)mkfs(\.\w+)?\b`),
		regexp.MustCompile(`(?i)\bdd\b[^;\n|&]*\bof=/dev/`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])(wipefs|mkswap)\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])(reboot|shutdown|halt|poweroff|telinit)\b`),
		regexp.MustCompile(`(?i)systemctl\s+(reboot|poweroff|halt|hibernate|kexec|isolate)\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])init\s+[06]\b`),
		regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;?\s*:`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])(format-volume|format\.com)\b`),
	}
	hardlineDesc = []string{
		"hardline: recursive delete of a filesystem root",
		"hardline: recursive delete of a filesystem root",
		"hardline: filesystem format (mkfs)",
		"hardline: raw disk write (dd of=/dev/...)",
		"hardline: destructive disk utility",
		"hardline: system power/reboot command",
		"hardline: systemctl power/reboot/isolate",
		"hardline: init 0/6",
		"hardline: fork bomb",
		"hardline: volume format",
	}

	dangerousRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])sudo\b`),
		regexp.MustCompile(`(?i)(^|[\s;|&(){}])doas\b`),
		regexp.MustCompile(`(?i)(curl|wget|fetch)\b[^;\n]*\|\s*(ba)?sh\b`),
		regexp.MustCompile(`(?i)(curl|wget|fetch)\b[^;\n]*\|\s*python`),
		regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?([0-7]*7[0-7]*[0-7]*|a\+rwx|777)\b`),
		regexp.MustCompile(`(?i)\bchown\s+-R\s+root\b`),
		regexp.MustCompile(`(?i)authorized_keys`),
		regexp.MustCompile(`(?i)>\s*/etc/`),
		regexp.MustCompile(`(?i)iptables\s+-F\b|ufw\s+disable|setenforce\s+0`),
		regexp.MustCompile(`(?i)\bkill\s+(-9\s+)?1\b`),
		regexp.MustCompile(`(?i)docker\s+.*--privileged`),
		regexp.MustCompile(`(?i)\beval\s+.*base64`),
		regexp.MustCompile(`(?i)curl\s+.*\|\s*sudo`),
		regexp.MustCompile(`(?i)\b(visudo|passwd)\b`),
		regexp.MustCompile(`(?i)tee\s+(-a\s+)?(/etc/|~/\.ssh/)`),
	}
	dangerousDesc = []string{
		"dangerous: sudo",
		"dangerous: doas",
		"dangerous: download piped to a shell",
		"dangerous: download piped to an interpreter",
		"dangerous: world-writable chmod",
		"dangerous: recursive chown to root",
		"dangerous: write involving authorized_keys",
		"dangerous: redirect into /etc",
		"dangerous: firewall / SELinux disable",
		"dangerous: kill PID 1",
		"dangerous: privileged docker",
		"dangerous: eval of decoded payload",
		"dangerous: curl piped to sudo",
		"dangerous: passwd/visudo",
		"dangerous: tee into a protected path",
	}
)

func detectCommand(command string) commandVerdict {
	if v := scanVariants(command, true); v.Hardline {
		return v
	}
	if v := scanVariants(command, false); v.Dangerous {
		return v
	}
	return commandVerdict{}
}

func scanVariants(command string, hardline bool) commandVerdict {
	variants := []string{command, strings.ReplaceAll(command, "\\/", "/")}
	for _, src := range []string{command, strings.ReplaceAll(command, "\\/", "/")} {
		variants = append(variants, cmdSplitRe.Split(src, -1)...)
	}
	for _, v := range variants {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if hardline {
			for i, re := range hardlineRes {
				if re.MatchString(v) || re.MatchString(command) {
					return commandVerdict{Hardline: true, Dangerous: true, Desc: hardlineDesc[i]}
				}
			}
		} else {
			for i, re := range dangerousRes {
				if re.MatchString(v) || re.MatchString(command) {
					return commandVerdict{Dangerous: true, Desc: dangerousDesc[i]}
				}
			}
		}
	}
	return commandVerdict{}
}
