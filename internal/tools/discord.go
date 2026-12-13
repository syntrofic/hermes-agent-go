package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

const (
	discordAPIBase            = "https://discord.com/api/v10"
	discordResponseBodyLimit  = 4 << 20
	discordErrorBodyLimit     = 64 << 10
	discordCapabilitiesMaxAge = 24 * time.Hour
	discordGuildMembersFlag   = (1 << 14) | (1 << 15)
	discordMessageContentFlag = (1 << 18) | (1 << 19)
)

const discordUserAgent = "Hermes-Agent (https://github.com/NousResearch/hermes-agent)"

var discordSnowflakeRE = regexp.MustCompile(`^[0-9]{1,20}$`)

type discordCapabilities struct {
	HasMembersIntent  bool `json:"has_members_intent"`
	HasMessageContent bool `json:"has_message_content"`
	Detected          bool `json:"detected"`
}

type discordCapabilityEntry struct {
	Caps discordCapabilities `json:"caps"`
	TS   float64             `json:"ts"`
}

type discordClient struct {
	base   string
	token  string
	client *http.Client
}

// These hooks are process-local test seams. Production always uses the
// official Discord endpoint and timeout.
var (
	discordTestBase           string
	discordTestClient         *http.Client
	discordTestNow            func() time.Time
	discordTestLaunchDetector func(*discordClient) discordCapabilities
)

func newDiscordClient(env Env, token string) *discordClient {
	base := strings.TrimSpace(discordTestBase)
	if base == "" {
		base = discordAPIBase
	}
	client := discordTestClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &discordClient{base: strings.TrimRight(base, "/"), token: token, client: client}
}

func discordProfileHome(env Env) string {
	if strings.TrimSpace(env.HermesHome) != "" {
		return env.HermesHome
	}
	return home.Dir()
}

// The active profile's .env is authoritative, including a deliberately empty
// value. The launch environment is only a single-profile fallback.
func discordBotToken(env Env) string {
	dir := discordProfileHome(env)
	if value, present := dotenv.ParseFile(filepath.Join(dir, ".env"))["DISCORD_BOT_TOKEN"]; present {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(os.Getenv("DISCORD_BOT_TOKEN"))
}

func discordAllowlist(env Env) ([]string, bool) {
	cfg, err := config.LoadUser(filepath.Join(discordProfileHome(env), "config.yaml"))
	if err != nil || cfg == nil {
		return nil, false
	}
	section, _ := cfg.M["discord"].(*pyval.Map)
	if section == nil {
		return nil, false
	}
	raw, present := section.Get("server_actions")
	if !present || raw == nil || raw == "" {
		return nil, false
	}
	var names []string
	switch value := raw.(type) {
	case string:
		names = strings.Split(value, ",")
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			names = append(names, text)
		}
	case []string:
		names = append(names, value...)
	default:
		return nil, false
	}
	known := map[string]bool{}
	for _, action := range discordActions {
		known[action.name] = true
	}
	seen := map[string]bool{}
	out := []string{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || !known[name] || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out, true
}

func discordAllowed(action string, allowlist []string, restricted bool) bool {
	if !restricted {
		return true
	}
	for _, name := range allowlist {
		if name == action {
			return true
		}
	}
	return false
}

func discordAvailableActionNames(caps discordCapabilities) []string {
	actions := []string{}
	for _, action := range discordActions {
		if !caps.HasMembersIntent && (action.name == "member_info" || action.name == "search_members") {
			continue
		}
		actions = append(actions, action.name)
	}
	return actions
}

func discordTokenCacheKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:16]
}

func discordCapabilityCachePath(env Env) string {
	return filepath.Join(discordProfileHome(env), "cache", "discord_capabilities.json")
}

func readDiscordCapabilityFile(path string) map[string]discordCapabilityEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return map[string]discordCapabilityEntry{}
	}
	value, err := pyval.FromJSON(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")))
	if err != nil {
		return map[string]discordCapabilityEntry{}
	}
	entries := map[string]discordCapabilityEntry{}
	for key, rawEntry := range discordMap(value) {
		entry := discordMap(rawEntry)
		caps := discordCapabilities{
			HasMembersIntent:  discordBool(discordMap(entry["caps"])["has_members_intent"]),
			HasMessageContent: discordBool(discordMap(entry["caps"])["has_message_content"]),
			Detected:          discordBool(discordMap(entry["caps"])["detected"]),
		}
		entries[key] = discordCapabilityEntry{Caps: caps, TS: discordFloat(entry["ts"])}
	}
	return entries
}

func loadDiscordCapabilities(env Env, token string, now time.Time) (discordCapabilities, bool) {
	entry, ok := readDiscordCapabilityFile(discordCapabilityCachePath(env))[discordTokenCacheKey(token)]
	if !ok || entry.TS <= 0 || now.Sub(time.Unix(0, int64(entry.TS*1e9))) >= discordCapabilitiesMaxAge {
		return discordCapabilities{}, false
	}
	return entry.Caps, true
}

func saveDiscordCapabilities(env Env, token string, caps discordCapabilities, now time.Time) {
	path := discordCapabilityCachePath(env)
	entries := readDiscordCapabilityFile(path)
	entries[discordTokenCacheKey(token)] = discordCapabilityEntry{Caps: caps, TS: float64(now.UnixNano()) / 1e9}
	raw, err := json.Marshal(entries)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func permissiveDiscordCapabilities() discordCapabilities {
	return discordCapabilities{HasMembersIntent: true, HasMessageContent: true}
}

func (c *discordClient) fetchCapabilities() discordCapabilities {
	caps := permissiveDiscordCapabilities()
	app, err := c.request(context.Background(), http.MethodGet, "/applications/@me", nil, nil, 5*time.Second)
	if err != nil {
		return caps
	}
	flags, _ := strconv.ParseInt(fmt.Sprint(discordMap(app)["flags"]), 10, 64)
	caps.HasMembersIntent = flags&discordGuildMembersFlag != 0
	caps.HasMessageContent = flags&discordMessageContentFlag != 0
	caps.Detected = true
	return caps
}

type discordAPIError struct {
	status int
	body   string
}

func (e *discordAPIError) Error() string {
	return fmt.Sprintf("Discord API error %d: %s", e.status, e.body)
}

func discordReadBody(body io.Reader, limit int, label string) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, &discordAPIError{status: 502, body: fmt.Sprintf("Discord API %s exceeded %d bytes.", label, limit)}
	}
	return data, nil
}

func (c *discordClient) request(ctx context.Context, method, path string, params map[string]string, body map[string]any, timeout time.Duration) (any, error) {
	endpoint := c.base + path
	if len(params) > 0 {
		values := url.Values{}
		for key, value := range params {
			values.Set(key, value)
		}
		endpoint += "?" + values.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bot "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", discordUserAgent)
	client := c.client
	if timeout > 0 {
		copy := *client
		copy.Timeout = timeout
		client = &copy
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	limit, label := discordResponseBodyLimit, "response body"
	if resp.StatusCode >= 400 {
		limit, label = discordErrorBodyLimit, "error body"
	}
	raw, err := discordReadBody(resp.Body, limit, label)
	if err != nil {
		if resp.StatusCode >= 400 {
			var apiErr *discordAPIError
			if errors.As(err, &apiErr) && apiErr.status == 502 {
				return nil, &discordAPIError{status: resp.StatusCode, body: apiErr.body}
			}
		}
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, &discordAPIError{status: resp.StatusCode, body: string(raw)}
	}
	value, err := pyval.FromJSON(raw)
	if err != nil {
		return nil, err
	}
	return value, nil
}

func discordMap(value any) map[string]any {
	switch typed := value.(type) {
	case *pyval.Map:
		return typed.M
	case map[string]any:
		return typed
	default:
		return map[string]any{}
	}
}

func discordList(value any) []any {
	switch typed := value.(type) {
	case []any:
		return typed
	case []map[string]any:
		out := make([]any, len(typed))
		for i := range typed {
			out[i] = typed[i]
		}
		return out
	default:
		return []any{}
	}
}

func discordValue(row map[string]any, key string) any {
	if value, ok := row[key]; ok {
		return value
	}
	return nil
}

func discordDefault(row map[string]any, key string, fallback any) any {
	if value, ok := row[key]; ok {
		return value
	}
	return fallback
}

func discordString(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

func discordInt(value any) int {
	switch typed := value.(type) {
	case int:
		return typed
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	case json.Number:
		n, _ := typed.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(typed)
		return n
	default:
		return 0
	}
}

func discordFloat(value any) float64 {
	switch number := value.(type) {
	case float64:
		return number
	case int64:
		return float64(number)
	case json.Number:
		parsed, _ := number.Float64()
		return parsed
	case string:
		parsed, _ := strconv.ParseFloat(number, 64)
		return parsed
	default:
		return 0
	}
}

func discordBool(value any) bool {
	if typed, ok := value.(bool); ok {
		return typed
	}
	return false
}

func discordJSON(value any) string { return pyval.JSONDumps(value) }

func discordObject(fields ...any) *pyval.Map {
	out := pyval.NewMap()
	for i := 0; i+1 < len(fields); i += 2 {
		out.Set(fmt.Sprint(fields[i]), fields[i+1])
	}
	return out
}

func discordListing(key string, items []any) string {
	return discordJSON(discordObject(key, items, "count", int64(len(items))))
}

func validateDiscordSnowflake(value, param string) error {
	if !discordSnowflakeRE.MatchString(value) {
		return fmt.Errorf("Invalid Discord %s: %s (expected 1-20 digit numeric string)", param, pyval.Repr(value))
	}
	return nil
}

func discordLimitParam(value any, fallback int) string {
	limit, ok := pythonInt(value)
	if !ok {
		limit = fallback
	}
	if limit > 100 {
		limit = 100
	}
	return strconv.Itoa(limit)
}

func discordMemberSummary(row map[string]any, full bool) *pyval.Map {
	user := discordMap(row["user"])
	bot := any(user["bot"])
	if bot == nil {
		bot = false
	}
	roles := any(row["roles"])
	if roles == nil {
		roles = []any{}
	}
	out := discordObject(
		"user_id", discordValue(user, "id"), "username", discordValue(user, "username"),
		"display_name", discordValue(user, "global_name"), "nickname", row["nick"],
		"avatar", discordValue(user, "avatar"), "bot", bot,
		"roles", roles, "joined_at", row["joined_at"], "premium_since", row["premium_since"],
	)
	if !full {
		out.Delete("avatar")
		out.Delete("joined_at")
		out.Delete("premium_since")
	}
	return out
}

func discordMessageSummary(row map[string]any) *pyval.Map {
	author := discordMap(row["author"])
	bot := any(author["bot"])
	if bot == nil {
		bot = false
	}
	content := any(row["content"])
	if content == nil {
		content = ""
	}
	attachments := []any{}
	for _, item := range discordList(row["attachments"]) {
		attachment := discordMap(item)
		attachments = append(attachments, discordObject("filename", attachment["filename"], "url", attachment["url"], "size", attachment["size"]))
	}
	reactions := []any{}
	for _, item := range discordList(row["reactions"]) {
		reaction := discordMap(item)
		emoji := discordMap(reaction["emoji"])
		reactions = append(reactions, discordObject("emoji", emoji["name"], "count", discordDefault(reaction, "count", int64(0))))
	}
	return discordObject(
		"id", row["id"], "content", content, "author", discordObject(
			"id", author["id"], "username", author["username"], "display_name", author["global_name"], "bot", bot,
		),
		"timestamp", row["timestamp"], "edited_timestamp", row["edited_timestamp"],
		"attachments", attachments, "reactions", reactions, "pinned", discordDefault(row, "pinned", false),
	)
}

var discordChannelTypes = map[int]string{
	0: "text", 2: "voice", 4: "category", 5: "announcement", 10: "announcement_thread",
	11: "public_thread", 12: "private_thread", 13: "stage", 15: "forum", 16: "media",
}

func discordChannelType(value any) string {
	id := discordInt(value)
	if name, ok := discordChannelTypes[id]; ok {
		return name
	}
	return fmt.Sprintf("unknown(%d)", id)
}

type discordAction struct {
	name      string
	signature string
	required  []string
	admin     bool
	run       func(*discordClient, map[string]any) (string, error)
}

func (c *discordClient) listGuilds(args map[string]any) (string, error) {
	value, err := c.request(context.Background(), http.MethodGet, "/users/@me/guilds", nil, nil, 0)
	if err != nil {
		return "", err
	}
	items := []*pyval.Map{}
	for _, raw := range discordList(value) {
		guild := discordMap(raw)
		owner := any(guild["owner"])
		if owner == nil {
			owner = false
		}
		items = append(items, discordObject(
			"id", guild["id"], "name", guild["name"], "icon", guild["icon"],
			"owner", owner, "permissions", guild["permissions"],
		))
	}
	return discordListing("guilds", discordAnySlice(items)), nil
}

func discordAnySlice[T any](values []T) []any {
	out := make([]any, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}

func (c *discordClient) serverInfo(args map[string]any) (string, error) {
	guildID := argString(args, "guild_id", "")
	if err := validateDiscordSnowflake(guildID, "guild_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/guilds/"+guildID, map[string]string{"with_counts": "true"}, nil, 0)
	if err != nil {
		return "", err
	}
	guild := discordMap(value)
	features := any(guild["features"])
	if features == nil {
		features = []any{}
	}
	return discordJSON(discordObject(
		"id", guild["id"], "name", guild["name"], "description", guild["description"], "icon", guild["icon"],
		"owner_id", guild["owner_id"], "member_count", guild["approximate_member_count"],
		"online_count", guild["approximate_presence_count"], "features", features,
		"premium_tier", guild["premium_tier"], "premium_subscription_count", guild["premium_subscription_count"],
		"verification_level", guild["verification_level"],
	)), nil
}

func (c *discordClient) listChannels(args map[string]any) (string, error) {
	guildID := argString(args, "guild_id", "")
	if err := validateDiscordSnowflake(guildID, "guild_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/guilds/"+guildID+"/channels", nil, nil, 0)
	if err != nil {
		return "", err
	}
	channels := discordList(value)
	categories := []map[string]any{}
	for _, raw := range channels {
		channel := discordMap(raw)
		if discordInt(channel["type"]) == 4 {
			categories = append(categories, channel)
		}
	}
	sort.SliceStable(categories, func(i, j int) bool {
		return discordInt(categories[i]["position"]) < discordInt(categories[j]["position"])
	})
	groups := map[string][]*pyval.Map{}
	var groupOrder []string
	for _, category := range categories {
		id := discordString(category["id"])
		groups[id] = []*pyval.Map{}
		groupOrder = append(groupOrder, id)
	}
	uncategorized := []*pyval.Map{}
	for _, raw := range channels {
		channel := discordMap(raw)
		if discordInt(channel["type"]) == 4 {
			continue
		}
		row := discordObject(
			"id", channel["id"], "name", discordValue(channel, "name"), "type", discordChannelType(channel["type"]),
			"position", discordValue(channel, "position"), "topic", channel["topic"], "nsfw", channel["nsfw"],
		)
		if row.M["name"] == nil {
			row.Set("name", "")
		}
		if row.M["position"] == nil {
			row.Set("position", 0)
		}
		if row.M["nsfw"] == nil {
			row.Set("nsfw", false)
		}
		parent := discordString(channel["parent_id"])
		if group, ok := groups[parent]; ok {
			groups[parent] = append(group, row)
		} else {
			uncategorized = append(uncategorized, row)
		}
	}
	result := []*pyval.Map{}
	if len(uncategorized) > 0 {
		sort.SliceStable(uncategorized, func(i, j int) bool {
			return discordInt(uncategorized[i].M["position"]) < discordInt(uncategorized[j].M["position"])
		})
		result = append(result, discordObject("category", nil, "channels", discordAnySlice(uncategorized)))
	}
	for _, id := range groupOrder {
		rows := groups[id]
		sort.SliceStable(rows, func(i, j int) bool { return discordInt(rows[i].M["position"]) < discordInt(rows[j].M["position"]) })
		category := map[string]any{}
		for _, candidate := range categories {
			if discordString(candidate["id"]) == id {
				category = candidate
				break
			}
		}
		result = append(result, discordObject("category", discordObject("id", category["id"], "name", category["name"]), "channels", discordAnySlice(rows)))
	}
	total := 0
	for _, group := range result {
		total += len(group.M["channels"].([]any))
	}
	return discordJSON(discordObject("channel_groups", discordAnySlice(result), "total_channels", int64(total))), nil
}

func (c *discordClient) channelInfo(args map[string]any) (string, error) {
	channelID := argString(args, "channel_id", "")
	if err := validateDiscordSnowflake(channelID, "channel_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/channels/"+channelID, nil, nil, 0)
	if err != nil {
		return "", err
	}
	channel := discordMap(value)
	nsfw := any(channel["nsfw"])
	if nsfw == nil {
		nsfw = false
	}
	rateLimit := any(channel["rate_limit_per_user"])
	if rateLimit == nil {
		rateLimit = int64(0)
	}
	return discordJSON(discordObject(
		"id", channel["id"], "name", channel["name"], "type", discordChannelType(channel["type"]),
		"guild_id", channel["guild_id"], "topic", channel["topic"], "nsfw", nsfw,
		"position", channel["position"], "parent_id", channel["parent_id"],
		"rate_limit_per_user", rateLimit, "last_message_id", channel["last_message_id"],
	)), nil
}

func (c *discordClient) listRoles(args map[string]any) (string, error) {
	guildID := argString(args, "guild_id", "")
	if err := validateDiscordSnowflake(guildID, "guild_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/guilds/"+guildID+"/roles", nil, nil, 0)
	if err != nil {
		return "", err
	}
	roles := []map[string]any{}
	for _, raw := range discordList(value) {
		roles = append(roles, discordMap(raw))
	}
	sort.SliceStable(roles, func(i, j int) bool { return discordInt(roles[i]["position"]) > discordInt(roles[j]["position"]) })
	items := []any{}
	for _, role := range roles {
		color := any(nil)
		if discordInt(role["color"]) != 0 {
			color = fmt.Sprintf("#%06x", discordInt(role["color"]))
		}
		defaultRoleBool := func(key string) any {
			if role[key] == nil {
				return false
			}
			return role[key]
		}
		items = append(items, discordObject(
			"id", role["id"], "name", role["name"], "color", color, "position", role["position"],
			"mentionable", defaultRoleBool("mentionable"), "managed", defaultRoleBool("managed"), "member_count", role["member_count"], "hoist", defaultRoleBool("hoist"),
		))
	}
	return discordListing("roles", items), nil
}

func (c *discordClient) memberInfo(args map[string]any) (string, error) {
	guildID, userID := argString(args, "guild_id", ""), argString(args, "user_id", "")
	if err := validateDiscordSnowflake(guildID, "guild_id"); err != nil {
		return "", err
	}
	if err := validateDiscordSnowflake(userID, "user_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/guilds/"+guildID+"/members/"+userID, nil, nil, 0)
	if err != nil {
		return "", err
	}
	return discordJSON(discordMemberSummary(discordMap(value), true)), nil
}

func (c *discordClient) searchMembers(args map[string]any) (string, error) {
	guildID := argString(args, "guild_id", "")
	if err := validateDiscordSnowflake(guildID, "guild_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/guilds/"+guildID+"/members/search", map[string]string{
		"query": argString(args, "query", ""), "limit": discordLimitParam(args["limit"], 20),
	}, nil, 0)
	if err != nil {
		return "", err
	}
	items := []any{}
	for _, raw := range discordList(value) {
		items = append(items, discordMemberSummary(discordMap(raw), false))
	}
	return discordListing("members", items), nil
}

func (c *discordClient) fetchMessages(args map[string]any) (string, error) {
	channelID := argString(args, "channel_id", "")
	if err := validateDiscordSnowflake(channelID, "channel_id"); err != nil {
		return "", err
	}
	before, after := argString(args, "before", ""), argString(args, "after", "")
	if before != "" {
		if err := validateDiscordSnowflake(before, "before"); err != nil {
			return "", err
		}
	}
	if after != "" {
		if err := validateDiscordSnowflake(after, "after"); err != nil {
			return "", err
		}
	}
	params := map[string]string{"limit": discordLimitParam(args["limit"], 50)}
	if before != "" {
		params["before"] = before
	}
	if after != "" {
		params["after"] = after
	}
	value, err := c.request(context.Background(), http.MethodGet, "/channels/"+channelID+"/messages", params, nil, 0)
	if err != nil {
		return "", err
	}
	items := []any{}
	for _, raw := range discordList(value) {
		items = append(items, discordMessageSummary(discordMap(raw)))
	}
	return discordListing("messages", items), nil
}

func (c *discordClient) listPins(args map[string]any) (string, error) {
	channelID := argString(args, "channel_id", "")
	if err := validateDiscordSnowflake(channelID, "channel_id"); err != nil {
		return "", err
	}
	value, err := c.request(context.Background(), http.MethodGet, "/channels/"+channelID+"/pins", nil, nil, 0)
	if err != nil {
		return "", err
	}
	items := []any{}
	for _, raw := range discordList(value) {
		message := discordMap(raw)
		content := []rune(discordString(message["content"]))
		if len(content) > 200 {
			content = content[:200]
		}
		items = append(items, discordObject(
			"id", message["id"], "content", string(content), "author", discordString(discordMap(message["author"])["username"]), "timestamp", message["timestamp"],
		))
	}
	return discordListing("pinned_messages", items), nil
}

func (c *discordClient) createThread(args map[string]any) (string, error) {
	channelID := argString(args, "channel_id", "")
	if err := validateDiscordSnowflake(channelID, "channel_id"); err != nil {
		return "", err
	}
	messageID := argString(args, "message_id", "")
	if messageID != "" {
		if err := validateDiscordSnowflake(messageID, "message_id"); err != nil {
			return "", err
		}
	}
	archive := argInt(args, "auto_archive_duration", 1440)
	body := discordObject("name", argString(args, "name", ""), "auto_archive_duration", archive)
	path := "/channels/" + channelID + "/threads"
	if messageID != "" {
		path = "/channels/" + channelID + "/messages/" + messageID + "/threads"
	} else {
		body.Set("type", 11)
	}
	value, err := c.request(context.Background(), http.MethodPost, path, nil, body.M, 0)
	if err != nil {
		return "", err
	}
	thread := discordMap(value)
	return discordJSON(discordObject("success", true, "thread_id", thread["id"], "name", thread["name"])), nil
}

func (c *discordClient) mutate(args map[string]any, method, path, success string) (string, error) {
	for _, field := range discordPathFields(path) {
		if err := validateDiscordSnowflake(argString(args, field, ""), field); err != nil {
			return "", err
		}
	}
	for _, field := range discordPathFields(path) {
		path = strings.ReplaceAll(path, "{"+field+"}", argString(args, field, ""))
	}
	if _, err := c.request(context.Background(), method, path, nil, nil, 0); err != nil {
		return "", err
	}
	message := success
	for _, field := range []string{"channel_id", "message_id", "guild_id", "user_id", "role_id"} {
		message = strings.ReplaceAll(message, "{"+field+"}", argString(args, field, ""))
	}
	return discordJSON(discordObject("success", true, "message", message)), nil
}

func discordPathFields(path string) []string {
	fields := []string{}
	for {
		start := strings.Index(path, "{")
		if start < 0 {
			return fields
		}
		rest := path[start+1:]
		end := strings.Index(rest, "}")
		if end < 0 {
			return fields
		}
		fields = append(fields, rest[:end])
		path = rest[end+1:]
	}
}

var discordActions = []discordAction{
	{name: "search_members", signature: "(guild_id, query)", required: []string{"guild_id", "query"}, run: (*discordClient).searchMembers},
	{name: "fetch_messages", signature: "(channel_id)", required: []string{"channel_id"}, run: (*discordClient).fetchMessages},
	{name: "create_thread", signature: "(channel_id, name)", required: []string{"channel_id", "name"}, run: (*discordClient).createThread},
	{name: "list_guilds", signature: "()", admin: true, run: (*discordClient).listGuilds},
	{name: "server_info", signature: "(guild_id)", required: []string{"guild_id"}, admin: true, run: (*discordClient).serverInfo},
	{name: "list_channels", signature: "(guild_id)", required: []string{"guild_id"}, admin: true, run: (*discordClient).listChannels},
	{name: "channel_info", signature: "(channel_id)", required: []string{"channel_id"}, admin: true, run: (*discordClient).channelInfo},
	{name: "list_roles", signature: "(guild_id)", required: []string{"guild_id"}, admin: true, run: (*discordClient).listRoles},
	{name: "member_info", signature: "(guild_id, user_id)", required: []string{"guild_id", "user_id"}, admin: true, run: (*discordClient).memberInfo},
	{name: "list_pins", signature: "(channel_id)", required: []string{"channel_id"}, admin: true, run: (*discordClient).listPins},
	{name: "pin_message", signature: "(channel_id, message_id)", required: []string{"channel_id", "message_id"}, admin: true, run: func(c *discordClient, args map[string]any) (string, error) {
		return c.mutate(args, http.MethodPut, "/channels/{channel_id}/pins/{message_id}", "Message {message_id} pinned.")
	}},
	{name: "unpin_message", signature: "(channel_id, message_id)", required: []string{"channel_id", "message_id"}, admin: true, run: func(c *discordClient, args map[string]any) (string, error) {
		return c.mutate(args, http.MethodDelete, "/channels/{channel_id}/pins/{message_id}", "Message {message_id} unpinned.")
	}},
	{name: "delete_message", signature: "(channel_id, message_id)", required: []string{"channel_id", "message_id"}, admin: true, run: func(c *discordClient, args map[string]any) (string, error) {
		return c.mutate(args, http.MethodDelete, "/channels/{channel_id}/messages/{message_id}", "Message {message_id} deleted.")
	}},
	{name: "add_role", signature: "(guild_id, user_id, role_id)", required: []string{"guild_id", "user_id", "role_id"}, admin: true, run: func(c *discordClient, args map[string]any) (string, error) {
		return c.mutate(args, http.MethodPut, "/guilds/{guild_id}/members/{user_id}/roles/{role_id}", "Role {role_id} added to user {user_id}.")
	}},
	{name: "remove_role", signature: "(guild_id, user_id, role_id)", required: []string{"guild_id", "user_id", "role_id"}, admin: true, run: func(c *discordClient, args map[string]any) (string, error) {
		return c.mutate(args, http.MethodDelete, "/guilds/{guild_id}/members/{user_id}/roles/{role_id}", "Role {role_id} removed from user {user_id}.")
	}},
}

func discordActionByName(admin bool, name string) (discordAction, bool) {
	for _, action := range discordActions {
		if action.admin == admin && action.name == name {
			return action, true
		}
	}
	return discordAction{}, false
}

func discordToolError(message string, extra map[string]any) string {
	runes := []rune(message)
	if len(runes) > 2048 {
		message = string(runes[:2048]) + "… [truncated]"
	}
	payload := discordObject("error", message)
	for key, value := range extra {
		payload.Set(key, value)
	}
	return discordJSON(payload)
}

const (
	discordNoManageMessages = "Bot lacks MANAGE_MESSAGES permission in this channel"
	discordViewHistory      = "Bot cannot view this channel (missing VIEW_CHANNEL or READ_MESSAGE_HISTORY)."
	discordRoleHierarchy    = "Either the bot lacks MANAGE_ROLES, or the target role sits higher than the bot's highest role."
)

func discord403Hint(action string) string {
	switch action {
	case "pin_message":
		return discordNoManageMessages + ". Ask the server admin to grant the bot a role that has MANAGE_MESSAGES, or a per-channel overwrite."
	case "unpin_message":
		return discordNoManageMessages + "."
	case "delete_message":
		return discordNoManageMessages + ", or cannot view the channel/message."
	case "create_thread":
		return "Bot lacks CREATE_PUBLIC_THREADS in this channel, or cannot view it."
	case "add_role":
		return discordRoleHierarchy + " Roles can only be assigned below the bot's own position in the role hierarchy."
	case "remove_role":
		return discordRoleHierarchy
	case "fetch_messages", "list_pins":
		return discordViewHistory
	case "channel_info":
		return "Bot cannot view this channel (missing VIEW_CHANNEL)."
	case "search_members":
		return "Likely missing the Server Members privileged intent — enable it in the Discord Developer Portal under your bot's settings."
	case "member_info":
		return "Bot cannot see this guild member (missing Server Members intent or insufficient permissions)."
	default:
		return ""
	}
}

func discordRun(admin bool, toolLabel string, args map[string]any, env Env) string {
	token := discordBotToken(env)
	if token == "" {
		return discordToolError("DISCORD_BOT_TOKEN not configured.", nil)
	}
	actionName := argString(args, "action", "")
	action, ok := discordActionByName(admin, actionName)
	if !ok {
		available := []string{}
		for _, candidate := range discordActions {
			if candidate.admin == admin {
				available = append(available, candidate.name)
			}
		}
		return discordToolError("Unknown action: "+actionName, map[string]any{"available_actions": discordAnySlice(available)})
	}
	allowlist, restricted := discordAllowlist(env)
	if restricted && !discordAllowed(actionName, allowlist, true) {
		allowed := strings.Join(allowlist, ", ")
		if allowed == "" {
			allowed = "<none>"
		}
		return discordToolError(fmt.Sprintf("Action '%s' is disabled by config (discord.server_actions). Allowed: %s", actionName, allowed), nil)
	}
	missing := []string{}
	for _, field := range action.required {
		if argString(args, field, "") == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return discordToolError(fmt.Sprintf("Missing required parameters for '%s': %s", actionName, strings.Join(missing, ", ")), nil)
	}
	result, err := action.run(newDiscordClient(env, token), args)
	if err == nil {
		return result
	}
	var apiErr *discordAPIError
	if errors.As(err, &apiErr) {
		message := err.Error()
		if apiErr.status == http.StatusForbidden {
			message = fmt.Sprintf("Discord API 403 (forbidden) on '%s'.", actionName)
			if hint := discord403Hint(actionName); hint != "" {
				message += " " + hint
			}
			message += " (Raw: " + apiErr.body + ")"
		}
		return discordToolError(message, nil)
	}
	return discordToolError("Unexpected error: "+err.Error(), nil)
}

func Discord(args map[string]any, env Env) string {
	return discordRun(false, "discord", args, env)
}

func DiscordAdmin(args map[string]any, env Env) string {
	return discordRun(true, "discord_admin", args, env)
}

func checkDiscordToolRequirements(env Env) bool { return discordBotToken(env) != "" }

func discordAvailableActions(admin bool, caps discordCapabilities, env Env) []string {
	allowlist, restricted := discordAllowlist(env)
	return discordFilterActions(discordAvailableActionNames(caps), allowlist, restricted, admin)
}

func discordFilterActions(actions, allowlist []string, restricted, admin bool) []string {
	filtered := []string{}
	for _, name := range actions {
		action, ok := discordActionByName(admin, name)
		if !ok || action.name == "" {
			continue
		}
		if restricted && !containsString(allowlist, name) {
			continue
		}
		filtered = append(filtered, name)
	}
	return filtered
}

func discordSchemaProperties() *pyval.Map {
	properties := discordObject(
		"action", discordObject("type", "string", "enum", []string{}),
		"guild_id", discordObject("type", "string", "description", "Discord server (guild) ID."),
		"channel_id", discordObject("type", "string", "description", "Discord channel ID."),
		"user_id", discordObject("type", "string", "description", "Discord user ID."),
		"role_id", discordObject("type", "string", "description", "Discord role ID."),
		"message_id", discordObject("type", "string", "description", "Discord message ID."),
		"query", discordObject("type", "string", "description", "Member name prefix to search for (search_members)."),
		"name", discordObject("type", "string", "description", "New thread name (create_thread)."),
		"limit", discordObject("type", "integer", "minimum", 1, "maximum", 100, "description", "Max results (default 50). Applies to fetch_messages, search_members."),
		"before", discordObject("type", "string", "description", "Snowflake ID for reverse pagination (fetch_messages)."),
		"after", discordObject("type", "string", "description", "Snowflake ID for forward pagination (fetch_messages)."),
		"auto_archive_duration", discordObject("type", "integer", "enum", []any{60, 1440, 4320, 10080}, "description", "Thread archive duration in minutes (create_thread, default 1440)."),
	)
	return properties
}

var discordCapabilityMemory sync.Map // map[discordCapabilityMemoryKey]discordCapabilities

type discordCapabilityMemoryKey struct {
	profile string
	token   string
}

func discordCapabilitiesForSchema(env Env, token string) discordCapabilities {
	key := discordCapabilityMemoryKey{profile: discordProfileHome(env), token: token}
	if caps, ok := discordCapabilityMemory.Load(key); ok {
		return caps.(discordCapabilities)
	}
	now := time.Now()
	if discordTestNow != nil {
		now = discordTestNow()
	}
	if caps, ok := loadDiscordCapabilities(env, token, now); ok {
		discordCapabilityMemory.Store(key, caps)
		return caps
	}
	caps := permissiveDiscordCapabilities()
	discordCapabilityMemory.Store(key, caps)
	go func() {
		client := newDiscordClient(env, token)
		detected := client.fetchCapabilities
		if discordTestLaunchDetector != nil {
			detected = func() discordCapabilities { return discordTestLaunchDetector(client) }
		}
		capabilities := detected()
		if !capabilities.Detected {
			return
		}
		saveDiscordCapabilities(env, token, capabilities, time.Now())
	}()
	return caps
}

func resetDiscordCapabilityCache() { discordCapabilityMemory = sync.Map{} }

func discordDynamicSchema(admin bool, env Env) (map[string]any, bool) {
	token := discordBotToken(env)
	if token == "" {
		return nil, false
	}
	caps := discordCapabilitiesForSchema(env, token)
	actions := discordAvailableActions(admin, caps, env)
	if len(actions) == 0 {
		return nil, false
	}
	name := "discord"
	lead, guidance := "Read and participate in a Discord server.", "Use the channel_id from the current conversation context. Use search_members to look up user IDs by name prefix."
	if admin {
		name = "discord_admin"
		lead, guidance = "Manage a Discord server via the REST API.", "Call list_guilds first to discover guild_ids, then list_channels for channel_ids. Runtime errors will tell you if the bot lacks a specific per-guild permission (e.g. MANAGE_ROLES for add_role)."
	}
	manifest := []string{}
	for _, action := range discordActions {
		if !containsString(actions, action.name) {
			continue
		}
		manifest = append(manifest, "  "+action.name+action.signature+"  — "+discordActionDescription(action.name))
	}
	note := ""
	if !caps.HasMessageContent && caps.Detected {
		affected := []string{}
		if containsString(actions, "fetch_messages") {
			affected = append(affected, "fetch_messages")
		}
		if containsString(actions, "list_pins") {
			affected = append(affected, "list_pins")
		}
		if len(affected) > 0 {
			note = "\n\nNOTE: Bot does NOT have the MESSAGE_CONTENT privileged intent. " + strings.Join(affected, " and ") + " will return message metadata (author, timestamps, attachments, reactions, pin state) but `content` will be empty for messages not sent as a direct mention to the bot or in DMs. Enable the intent in the Discord Developer Portal to see all content."
		}
	}
	properties := discordSchemaProperties()
	properties.M["action"] = discordObject("type", "string", "enum", actions)
	function := discordObject("name", name, "description", lead+"\n\nAvailable actions:\n"+strings.Join(manifest, "\n")+"\n\n"+guidance+note,
		"parameters", discordObject("type", "object", "properties", properties, "required", []any{"action"}))
	value, err := discordPlainValue(function)
	if err != nil {
		return nil, false
	}
	result, ok := value.(map[string]any)
	return result, ok
}

func discordPlainValue(value any) (any, error) {
	switch typed := value.(type) {
	case *pyval.Map:
		out := make(map[string]any, len(typed.M))
		for key, child := range typed.M {
			converted, err := discordPlainValue(child)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = child
		}
		return out, nil
	case int:
		return int64(typed), nil
	default:
		return value, nil
	}
}

func discordActionDescription(name string) string {
	descriptions := map[string]string{
		"list_guilds": "list servers the bot is in", "server_info": "server details + member counts",
		"list_channels": "all channels grouped by category", "channel_info": "single channel details",
		"list_roles": "roles sorted by position", "member_info": "lookup a specific member",
		"search_members": "find members by name prefix", "fetch_messages": "recent messages; optional before/after snowflakes",
		"list_pins": "pinned messages in a channel", "pin_message": "pin a message", "unpin_message": "unpin a message",
		"delete_message": "delete a message", "create_thread": "create a public thread; optional message_id anchor",
		"add_role": "assign a role", "remove_role": "remove a role",
	}
	return descriptions[name]
}
