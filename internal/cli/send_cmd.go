package cli

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/gatewayattach"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("send", cmdSend) }

var whatsappPhone = regexp.MustCompile(`^\+?[0-9\s().-]+$`)
var whatsappParticipant = regexp.MustCompile(`^[0-9]+@(s\.whatsapp\.net|lid)$`)

func whatsappJID(value string) string {
	v := strings.TrimSpace(value)
	if user, domain, ok := strings.Cut(v, "@"); ok {
		number, _, _ := strings.Cut(user, ":")
		return number + "@" + domain
	}
	if whatsappPhone.MatchString(v) {
		n := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, v)
		if n != "" {
			return n + "@s.whatsapp.net"
		}
	}
	return v
}

func sendMessageBody(c *Ctx) (string, bool) {
	if message := strArg(c, "message"); message != "" {
		return message, true
	}
	path := strArg(c, "file")
	if path == "" && interactive(c) {
		return "", true
	}
	if path == "" || path == "-" {
		b, err := io.ReadAll(c.Stdin)
		if err != nil {
			fmt.Fprintln(c.Stderr, "hermes send: cannot read stdin")
			return "", false
		}
		return string(b), true
	}
	b, err := os.ReadFile(path)
	if err != nil {
		var reason string
		switch {
		case os.IsNotExist(err):
			reason = "[Errno 2] No such file or directory: " + pyval.Repr(path)
		case os.IsPermission(err):
			reason = "[Errno 13] Permission denied: " + pyval.Repr(path)
		default:
			reason = err.Error()
		}
		fmt.Fprintf(c.Stderr, "hermes send: cannot read %s: %s\n", path, reason)
		return "", false
	}
	if !utf8.Valid(b) {
		fmt.Fprintf(c.Stderr, "hermes send: %s is not a text file. --file reads the message *body* (logs, reports, markdown).\n", path)
		fmt.Fprintln(c.Stderr, "To send an image/document/audio file as a native attachment, reference it with MEDIA: in the message text instead:")
		fmt.Fprintf(c.Stderr, "  hermes send --to telegram \"MEDIA:%s\"\n  hermes send --to telegram \"optional caption MEDIA:%s\"\n", path, path)
		fmt.Fprintf(c.Stderr, "Add [[as_document]] to deliver an image as an uncompressed file:\n  hermes send --to telegram \"[[as_document]] MEDIA:%s\"\n", path)
		return "", false
	}
	raw := strings.TrimPrefix(string(b), "\ufeff")
	return strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n"), true
}

func cmdSend(c *Ctx) int {
	if gatewayattach.RunElsewhereVerdict(home.Dir()) != nil {
		fmt.Fprintln(c.Stderr, "hermes send: this profile runs on another backend. Send from that backend instead.")
		return 1
	}
	if boolArg(c, "list_targets") {
		return listSendTargets(c)
	}
	target := strings.TrimSpace(strArg(c, "to"))
	if target == "" {
		fmt.Fprintln(c.Stderr, "hermes send: --to PLATFORM[:channel[:thread]] is required\nExamples:\n  hermes send --to telegram \"hello\"\n  hermes send --to discord:#ops --file report.md\n  hermes send --list      # list available targets")
		return 2
	}
	platform, ref, _ := strings.Cut(target, ":")
	platform = strings.ToLower(strings.TrimSpace(platform))
	mentions := stringListArg(c, "mentions")
	if len(mentions) > 0 && platform != "whatsapp" {
		fmt.Fprintln(c.Stderr, "hermes send: --mention is only supported for WhatsApp targets.")
		return 2
	}
	var invalid []string
	for _, v := range mentions {
		if !whatsappParticipant.MatchString(whatsappJID(v)) {
			invalid = append(invalid, v)
		}
	}
	if len(invalid) > 0 {
		fmt.Fprintf(c.Stderr, "hermes send: invalid --mention value(s): %s. Use a phone number or participant JID.\n", strings.Join(invalid, ", "))
		return 2
	}
	message, ok := sendMessageBody(c)
	if !ok {
		return 2
	}
	if strings.TrimSpace(message) == "" {
		fmt.Fprintln(c.Stderr, "hermes send: no message provided. Pass text as a positional argument, use --file PATH, or pipe data via stdin.")
		return 2
	}
	if subject := strArg(c, "subject"); subject != "" {
		message = subject + "\n\n" + strings.TrimLeftFunc(message, unicode.IsSpace)
	}
	req, err := resolveSendRequest(platform, strings.TrimSpace(ref), message, mentions)
	var result *pyval.Map
	if err == nil {
		result, err = req.send()
	}
	if err != nil {
		result = peerObject("error", peerDisplay(err.Error()))
	}
	if boolArg(c, "json") {
		fmt.Fprintln(c.Stdout, pyJSONIndent2(result))
	} else if !boolArg(c, "quiet") {
		if err != nil {
			fmt.Fprintln(c.Stderr, "hermes send:", peerDisplay(err.Error()))
		} else if note := authString(result, "note"); note != "" {
			fmt.Fprintln(c.Stdout, peerDisplay(note))
		} else {
			fmt.Fprintln(c.Stdout, "sent")
		}
	}
	if err != nil {
		return 1
	}
	return 0
}

func sendEnv(key string) string {
	value, _ := config.GetEnvValuePreferDotenv(key)
	return strings.TrimSpace(value)
}
