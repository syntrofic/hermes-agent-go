package pairing

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// allowlistEnv is _allowlist_env_for_platform for the bundled platform plugins
// (gateway_env.py AUTHZ plus adapter registrations), as resolved by official v0.23.6.
var allowlistEnv = map[string]string{
	"a2a": "A2A_ALLOWED_USERS", "bluebubbles": "BLUEBUBBLES_ALLOWED_USERS", "buzz": "BUZZ_ALLOWED_USERS",
	"discord": "DISCORD_ALLOWED_USERS", "email": "EMAIL_ALLOWED_USERS", "google_chat": "GOOGLE_CHAT_ALLOWED_USERS",
	"irc": "IRC_ALLOWED_USERS", "line": "LINE_ALLOWED_USERS", "matrix": "MATRIX_ALLOWED_USERS",
	"mattermost": "MATTERMOST_ALLOWED_USERS", "ntfy": "NTFY_ALLOWED_USERS", "photon": "PHOTON_ALLOWED_USERS",
	"signal": "SIGNAL_ALLOWED_USERS", "simplex": "SIMPLEX_ALLOWED_USERS", "slack": "SLACK_ALLOWED_USERS",
	"sms": "SMS_ALLOWED_USERS", "teams": "TEAMS_ALLOWED_USERS", "telegram": "TELEGRAM_ALLOWED_USERS",
	"whatsapp": "WHATSAPP_ALLOWED_USERS", "whatsapp_cloud": "WHATSAPP_CLOUD_ALLOWED_USERS",
}

var (
	safeIdentifierRe = regexp.MustCompile(`^[A-Za-z0-9@.+\-]+$`)
)

func usesWhatsAppIdentity(platform string) bool {
	p := strings.ToLower(strings.TrimSpace(platform))
	return p == "whatsapp" || p == "whatsapp_cloud"
}

// NormalizeWhatsApp is normalize_whatsapp_identifier.
func NormalizeWhatsApp(v string) string {
	s := strings.Replace(strings.TrimSpace(v), "+", "", 1)
	s, _, _ = strings.Cut(s, ":")
	s, _, _ = strings.Cut(s, "@")
	return s
}

func normalizeUserID(platform, userID string) string {
	raw := strings.TrimSpace(userID)
	if usesWhatsAppIdentity(platform) {
		if n := NormalizeWhatsApp(raw); n != "" {
			return n
		}
	}
	return raw
}

func lidSessionDir() string {
	return HermesDir(home.Dir(), "platforms/whatsapp/session", "whatsapp/session")
}

func readMapping(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	v, err := pyval.FromJSON(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")))
	if err != nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return NormalizeWhatsApp(s)
	}
	return NormalizeWhatsApp(pyval.Str(v))
}

// expandWhatsAppAliases is expand_whatsapp_aliases over the bridge's lid-mapping files.
func expandWhatsAppAliases(id string) map[string]bool {
	n := NormalizeWhatsApp(id)
	out := map[string]bool{}
	if n == "" {
		return out
	}
	dir := lidSessionDir()
	queue := []string{n}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == "" || out[cur] || !safeIdentifierRe.MatchString(cur) {
			continue
		}
		out[cur] = true
		for _, suf := range []string{"", "_reverse"} {
			if m := readMapping(filepath.Join(dir, "lid-mapping-"+cur+suf+".json")); m != "" && !out[m] {
				queue = append(queue, m)
			}
		}
	}
	return out
}

func userIDAliases(platform, userID string) map[string]bool {
	raw := strings.TrimSpace(userID)
	out := map[string]bool{}
	if raw == "" {
		return out
	}
	out[raw] = true
	out[normalizeUserID(platform, raw)] = true
	if usesWhatsAppIdentity(platform) {
		for a := range expandWhatsAppAliases(raw) {
			out[a] = true
		}
	}
	delete(out, "")
	return out
}

func userIDsMatch(platform, left, right string) bool {
	l := userIDAliases(platform, left)
	if len(l) == 0 {
		return false
	}
	for a := range userIDAliases(platform, right) {
		if l[a] {
			return true
		}
	}
	return false
}

func matchingIDs(platform string, approved *pyval.Map, userID string) []string {
	var out []string
	for _, k := range approved.Keys {
		if userIDsMatch(platform, k, userID) {
			out = append(out, k)
		}
	}
	return out
}

func splitAllowlist(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// configuredAllowlist is _configured_allowlist: (env var, ids) when an allowlist is set.
func configuredAllowlist(platform string) (string, []string, bool) {
	env := allowlistEnv[strings.ToLower(strings.TrimSpace(platform))]
	if env == "" {
		return "", nil, false
	}
	cur, _ := dotenv.Get(home.EnvPath(), env)
	cur = strings.TrimSpace(cur)
	if cur == "" {
		return "", nil, false
	}
	return env, splitAllowlist(cur), true
}

func writeAllowlist(env string, ids []string) {
	if len(ids) > 0 {
		v := strings.Join(ids, ",")
		dotenv.Save(home.EnvPath(), env, v)
	} else {
		dotenv.Remove(home.EnvPath(), env)
	}
}

func syncAllowlistAdd(platform, userID string) {
	env, ids, ok := configuredAllowlist(platform)
	if !ok {
		return
	}
	for _, id := range ids {
		if id == "*" || id == userID {
			return
		}
	}
	writeAllowlist(env, append(ids, userID))
}

func syncAllowlistRemove(platform, userID string) {
	env, ids, ok := configuredAllowlist(platform)
	if !ok {
		return
	}
	var keep []string
	for _, id := range ids {
		if strings.TrimSpace(id) == "*" || !userIDsMatch(platform, id, userID) {
			keep = append(keep, id)
		}
	}
	if len(keep) == len(ids) {
		return
	}
	writeAllowlist(env, keep)
}
