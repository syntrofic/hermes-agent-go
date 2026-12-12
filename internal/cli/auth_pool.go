package cli

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Exact stored keys beat aliases. In particular, editing a residual pool
// named "or" must never edit the working "openrouter" pool.
func authPoolName(pool *pyval.Map, input string) string {
	input = strings.TrimSpace(input)
	for _, key := range pool.Keys {
		rows, _ := pool.M[key].([]any)
		if len(rows) > 0 && strings.EqualFold(key, input) {
			return key
		}
	}
	return authProviderName(input)
}

func authProviderName(input string) string {
	key := strings.TrimSpace(strings.ToLower(input))
	if key == "" {
		return ""
	}
	switch key {
	case "or", "open-router":
		return "openrouter"
	case "grok-oauth", "x-ai-oauth", "xai-grok-oauth":
		return "xai-oauth"
	}
	if id := authCatalog.Aliases[key]; id != "" {
		return id
	}
	if _, known := authCatalog.Providers[key]; known {
		return key
	}
	if cfg, err := config.LoadUser(home.ConfigPath()); err == nil {
		if keyed, ok := cfg.M["providers"].(*pyval.Map); ok {
			for _, name := range keyed.Keys {
				if strings.EqualFold(key, name) {
					return name
				}
				if def, ok := keyed.M[name].(*pyval.Map); ok && strings.EqualFold(key, authString(def, "name")) {
					return name
				}
			}
		}
		if custom, ok := cfg.M["custom_providers"].([]any); ok {
			for _, entry := range custom {
				if def, ok := entry.(*pyval.Map); ok && strings.EqualFold(key, authString(def, "name")) {
					return "custom:" + strings.ReplaceAll(key, " ", "-")
				}
			}
		}
	}
	return key
}

func authString(row *pyval.Map, k string) string {
	if row == nil || row.M[k] == nil {
		return ""
	}
	return pyval.Str(row.M[k])
}

// Only public metadata is sent to the terminal. Never print raw API errors
// or tokens, even if provider code copied one into a label or reason field.
func authPublic(row *pyval.Map, value string) string {
	for _, key := range []string{"access_token", "refresh_token", "api_key", "agent_key", "id_token", "client_secret", "anon_token"} {
		if secret, ok := row.M[key].(string); ok && secret != "" {
			value = strings.ReplaceAll(value, secret, "<redacted>")
		}
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}

func authLabel(row *pyval.Map) string {
	label := authString(row, "label")
	if label == "" {
		label = authString(row, "source")
	}
	return authPublic(row, label)
}

func authPriority(row *pyval.Map) int {
	n, _ := strconv.Atoi(authString(row, "priority"))
	return n
}

func authSourceRank(row *pyval.Map) int {
	source := authString(row, "source")
	if source == "manual" || strings.HasPrefix(source, "manual:") {
		return -1
	}
	ranked := []string{"env:ANTHROPIC_TOKEN", "env:CLAUDE_CODE_OAUTH_TOKEN", "hermes_pkce", "claude_code", "env:ANTHROPIC_API_KEY"}
	if n := slices.Index(ranked, source); n >= 0 {
		return n
	}
	return len(ranked)
}

func orderAuthRows(rows []*pyval.Map, name string) {
	sort.SliceStable(rows, func(i, j int) bool {
		if name == "anthropic" {
			left, right := authSourceRank(rows[i]), authSourceRank(rows[j])
			if left != right {
				return left < right
			}
		}
		return authPriority(rows[i]) < authPriority(rows[j])
	})
	if name == "anthropic" {
		for i, row := range rows {
			row.Set("priority", int64(i))
		}
	}
}

func authRows(pool *pyval.Map, name string) ([]*pyval.Map, error) {
	list, ok := pool.M[name].([]any)
	if !ok && pool.M[name] != nil {
		return nil, errors.New("Invalid credential pool.")
	}
	rows := make([]*pyval.Map, 0, len(list))
	for _, v := range list {
		row, ok := v.(*pyval.Map)
		if !ok || row == nil {
			return nil, errors.New("Invalid credential pool entry.")
		}
		rows = append(rows, row)
	}
	orderAuthRows(rows, name)
	return rows, nil
}

func authContains(text string, tokens ...string) bool {
	for _, token := range tokens {
		if strings.Contains(text, token) {
			return true
		}
	}
	return false
}

func authCooldown(row *pyval.Map, now time.Time) string {
	reason := strings.TrimSpace(authPublic(row, authString(row, "last_error_reason")))
	suffix := ""
	if reason != "" {
		suffix = " " + reason
	}
	switch authString(row, "last_status") {
	case oauth.StatusDead:
		return " signed out" + suffix + " (left rotation; sign in again)"
	case oauth.StatusExhausted:
	default:
		return ""
	}
	message := strings.ToLower(authString(row, "last_error_message"))
	reason = strings.ToLower(reason)
	code := authString(row, "last_error_code")
	if code != "" && code != "0" {
		suffix += " (" + code + ")"
	}
	head := " exhausted" + suffix
	switch {
	case code == "429" || authContains(reason, "rate_limit", "usage_limit", "quota", "exhausted") || authContains(message, "rate limit", "usage limit", "quota", "too many requests"):
		head = " rate-limited" + suffix
	case code == "401" || code == "403" || authContains(reason, "invalid_token", "invalid_grant", "unauthorized", "forbidden", "auth") || authContains(message, "unauthorized", "forbidden", "expired", "revoked", "invalid token", "authentication"):
		return " auth failed" + suffix + " (re-auth may be required)"
	}
	when, ok := oauth.ExhaustedUntil(row, false)
	if !ok {
		return head
	}
	remaining := int(math.Ceil(when - float64(now.UnixNano())/1e9))
	if remaining <= 0 {
		return head + " (ready to retry)"
	}
	value := []int{remaining / 86400, remaining / 3600 % 24, remaining / 60 % 60, remaining % 60}
	parts := make([]string, 0, 2)
	for i, unit := range []string{"d", "h", "m", "s"} {
		if value[i] > 0 || len(parts) > 0 {
			parts = append(parts, strconv.Itoa(value[i])+unit)
		}
		if len(parts) == 2 {
			break
		}
	}
	return head + " (" + strings.Join(parts, " ") + " left)"
}

func authAvailable(row *pyval.Map, now time.Time, sole bool) bool {
	if authString(row, "last_status") == oauth.StatusDead {
		return false
	}
	until, blocked := oauth.ExhaustedUntil(row, sole)
	return !blocked || until <= float64(now.UnixNano())/1e9
}

func authNotice(c *Ctx, name string) {
	if name != "" && name != "anthropic" && name != "openai-codex" {
		return
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return
	}
	if adopt, _ := config.GetNested(cfg, []string{"auth", "adopt_external_logins"}); adopt == false {
		fmt.Fprintln(c.Stdout, "External CLI logins (Codex CLI, Claude Code) are not adopted: auth.adopt_external_logins is false. Hermes uses only its own logins; run `hermes auth add <provider>` to add one.")
	}
}

func cmdAuthList(c *Ctx) int {
	store := oauth.DefaultStore()
	pool, err := store.ReadCredentialPool()
	if err != nil {
		return authFailure(c, err)
	}
	filter := authPoolName(pool, strArg(c, "provider"))
	if err := seedAuthEnv(store, filter); err != nil {
		return authFailure(c, err)
	}
	pool, err = store.ReadCredentialPool()
	if err != nil {
		return authFailure(c, err)
	}
	names := slices.Clone(pool.Keys)
	if filter != "" {
		names = []string{filter}
	}
	slices.Sort(names)
	now := time.Now()
	for _, name := range names {
		rows, err := authRows(pool, name)
		if err != nil {
			return authFailure(c, err)
		}
		if len(rows) == 0 {
			continue
		}
		if name == "nous" && authGuest(rows) {
			printAuthGuest(c)
			fmt.Fprintln(c.Stdout)
			continue
		}
		fmt.Fprintf(c.Stdout, "%s (%d credentials):\n", name, len(rows))
		selected := false
		for i, row := range rows {
			marker := ""
			if !selected && authAvailable(row, now, len(rows) == 1) {
				selected = true
				marker = " ←"
			}
			source := strings.TrimPrefix(authString(row, "source"), "manual:")
			if source == "" {
				source = "manual"
			}
			kind := authString(row, "auth_type")
			if kind == "" {
				kind = "api_key"
			}
			line := fmt.Sprintf("  #%d  %-20s %-7s id=%s priority=%d %s%s%s", i+1, authLabel(row), kind, authString(row, "id"), authPriority(row), source, authCooldown(row, now), marker)
			fmt.Fprintln(c.Stdout, authPublic(row, strings.TrimRight(line, " ")))
		}
		fmt.Fprintln(c.Stdout)
	}
	authNotice(c, filter)
	return 0
}

func authFailure(c *Ctx, err error) int {
	fmt.Fprintln(c.Stderr, err)
	return 1
}
