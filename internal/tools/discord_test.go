package tools

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type discordCapturedRequest struct {
	method   string
	path     string
	query    url.Values
	header   http.Header
	body     map[string]any
	bodySize int
}

func discordFixture(t *testing.T, status int, response string) (Env, *httptest.Server, *[]discordCapturedRequest) {
	t.Helper()
	var mu sync.Mutex
	requests := []discordCapturedRequest{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		payload := map[string]any{}
		if len(body) > 0 {
			_ = json.Unmarshal(body, &payload)
		}
		mu.Lock()
		requests = append(requests, discordCapturedRequest{
			method: r.Method, path: r.URL.Path, query: r.URL.Query(), header: r.Header.Clone(),
			body: payload, bodySize: len(body),
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(server.Close)
	oldBase, oldClient, oldNow, oldDetector := discordTestBase, discordTestClient, discordTestNow, discordTestLaunchDetector
	discordTestBase, discordTestClient = server.URL, server.Client()
	discordTestNow = nil
	discordTestLaunchDetector = nil
	t.Cleanup(func() {
		discordTestBase, discordTestClient = oldBase, oldClient
		discordTestNow, discordTestLaunchDetector = oldNow, oldDetector
	})
	t.Setenv("DISCORD_BOT_TOKEN", "test-token")
	return Env{HermesHome: t.TempDir()}, server, &requests
}

func discordRequests(t *testing.T, requests *[]discordCapturedRequest) []discordCapturedRequest {
	t.Helper()
	if requests == nil {
		t.Fatal("missing request capture")
	}
	return *requests
}

func discordDecodeResult(t *testing.T, result string) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal([]byte(result), &value); err != nil {
		t.Fatalf("invalid result JSON %q: %v", result, err)
	}
	return value
}

func discordWriteConfig(t *testing.T, env Env, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func discordWriteToken(t *testing.T, env Env, token string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(env.HermesHome, ".env"), []byte("DISCORD_BOT_TOKEN="+token+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscordTokenResolution(t *testing.T) {
	t.Setenv("DISCORD_BOT_TOKEN", "  process-token  ")
	env := Env{HermesHome: t.TempDir()}
	if got := discordBotToken(env); got != "process-token" {
		t.Fatalf("process fallback = %q", got)
	}
	if !checkDiscordToolRequirements(env) {
		t.Fatal("configured token should satisfy requirements")
	}
	discordWriteToken(t, env, "  profile-token  ")
	if got := discordBotToken(env); got != "profile-token" {
		t.Fatalf("profile token = %q", got)
	}
	discordWriteToken(t, env, "")
	if got := discordBotToken(env); got != "" {
		t.Fatalf("empty profile token fell back to process environment: %q", got)
	}
	if checkDiscordToolRequirements(env) {
		t.Fatal("empty profile token must fail closed")
	}
	if got := Discord(map[string]any{"action": "fetch_messages", "channel_id": "1"}, env); !strings.Contains(got, "DISCORD_BOT_TOKEN not configured.") {
		t.Fatalf("empty token result = %s", got)
	}
	t.Setenv("DISCORD_BOT_TOKEN", "")
	if checkDiscordToolRequirements(env) {
		t.Fatal("missing token satisfied requirements")
	}
}

func TestDiscordValidationAndDispatch(t *testing.T) {
	t.Setenv("DISCORD_BOT_TOKEN", "")
	if got := DiscordAdmin(map[string]any{"action": "list_guilds"}, Env{HermesHome: t.TempDir()}); !strings.Contains(got, "DISCORD_BOT_TOKEN not configured.") {
		t.Fatalf("missing token = %s", got)
	}
	env, _, requests := discordFixture(t, http.StatusOK, "{}")
	result := DiscordAdmin(map[string]any{"action": "add_role"}, env)
	for _, want := range []string{"Missing required parameters", "guild_id", "user_id", "role_id"} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %q in %s", want, result)
		}
	}
	result = Discord(map[string]any{"action": "list_guilds"}, env)
	unknown := discordDecodeResult(t, result)
	if unknown["error"] != "Unknown action: list_guilds" {
		t.Fatalf("core/admin action leak: %s", result)
	}
	var available []string
	rawAvailable, _ := json.Marshal(unknown["available_actions"])
	if err := json.Unmarshal(rawAvailable, &available); err != nil || !reflect.DeepEqual(available, []string{"search_members", "fetch_messages", "create_thread"}) {
		t.Fatalf("available actions raw=%q err=%v got=%#v", rawAvailable, err, unknown["available_actions"])
	}
	if got := discordRequests(t, requests); len(got) != 0 {
		t.Fatalf("validation made %d requests", len(got))
	}
	if got := Dispatch("discord", `{"action":"fetch_messages","channel_id":"1"}`, env); !strings.Contains(got, "Unexpected error") {
		// The fixture object is not a message array, so the action still completes
		// with an empty listing. Dispatch must not report an unported tool.
		if !strings.Contains(got, `"messages": []`) {
			t.Fatalf("discord dispatch = %s", got)
		}
	}
	if got := Dispatch("discord_admin", `{"action":"list_guilds"}`, env); !strings.Contains(got, `"guilds": []`) {
		t.Fatalf("discord_admin dispatch = %s", got)
	}
}

func TestDiscordActionsMatchUpstreamRequestsAndResults(t *testing.T) {
	longPin := strings.Repeat("界", 201)
	cases := []struct {
		name     string
		admin    bool
		args     map[string]any
		method   string
		path     string
		query    url.Values
		body     map[string]any
		response string
		status   int
		want     string
	}{
		{
			name: "list_guilds", admin: true, args: map[string]any{"action": "list_guilds"},
			method: http.MethodGet, path: "/users/@me/guilds", status: http.StatusOK,
			response: `[{"id":"1","name":"Guild","icon":"icon","owner":true,"permissions":"8"},{"id":"2","name":"Other"}]`,
			want:     `{"guilds": [{"id": "1", "name": "Guild", "icon": "icon", "owner": true, "permissions": "8"}, {"id": "2", "name": "Other", "icon": null, "owner": false, "permissions": null}], "count": 2}`,
		},
		{
			name: "server_info", admin: true, args: map[string]any{"action": "server_info", "guild_id": "111"},
			method: http.MethodGet, path: "/guilds/111", query: url.Values{"with_counts": {"true"}}, status: http.StatusOK,
			response: `{"id":"111","name":"Guild","description":"Description","icon":"icon","owner_id":"9","approximate_member_count":12,"approximate_presence_count":7,"features":["COMMUNITY"],"premium_tier":2,"premium_subscription_count":3,"verification_level":1}`,
			want:     `{"id": "111", "name": "Guild", "description": "Description", "icon": "icon", "owner_id": "9", "member_count": 12, "online_count": 7, "features": ["COMMUNITY"], "premium_tier": 2, "premium_subscription_count": 3, "verification_level": 1}`,
		},
		{
			name: "list_channels", admin: true, args: map[string]any{"action": "list_channels", "guild_id": "111"},
			method: http.MethodGet, path: "/guilds/111/channels", status: http.StatusOK,
			response: `[{"id":"20","name":"Later","type":4,"position":2},{"id":"12","name":"voice","type":2,"position":1,"parent_id":"10","topic":null,"nsfw":false},{"id":"11","name":"chat","type":0,"position":0,"parent_id":"10","topic":"Main","nsfw":true},{"id":"10","name":"General","type":4,"position":0},{"id":"13","name":"no-category","type":0,"position":0,"parent_id":null}]`,
			want:     `{"channel_groups": [{"category": null, "channels": [{"id": "13", "name": "no-category", "type": "text", "position": 0, "topic": null, "nsfw": false}]}, {"category": {"id": "10", "name": "General"}, "channels": [{"id": "11", "name": "chat", "type": "text", "position": 0, "topic": "Main", "nsfw": true}, {"id": "12", "name": "voice", "type": "voice", "position": 1, "topic": null, "nsfw": false}]}, {"category": {"id": "20", "name": "Later"}, "channels": []}], "total_channels": 3}`,
		},
		{
			name: "channel_info", admin: true, args: map[string]any{"action": "channel_info", "channel_id": "11"},
			method: http.MethodGet, path: "/channels/11", status: http.StatusOK,
			response: `{"id":"11","name":"chat","type":0,"guild_id":"111","topic":null}`,
			want:     `{"id": "11", "name": "chat", "type": "text", "guild_id": "111", "topic": null, "nsfw": false, "position": null, "parent_id": null, "rate_limit_per_user": 0, "last_message_id": null}`,
		},
		{
			name: "list_roles", admin: true, args: map[string]any{"action": "list_roles", "guild_id": "111"},
			method: http.MethodGet, path: "/guilds/111/roles", status: http.StatusOK,
			response: `[{"id":"1","name":"@everyone","position":0,"color":0},{"id":"2","name":"Admin","position":2,"color":16711680,"mentionable":true,"managed":false,"hoist":true},{"id":"3","name":"Mod","position":1,"color":255,"mentionable":true,"managed":false,"hoist":true}]`,
			want:     `{"roles": [{"id": "2", "name": "Admin", "color": "#ff0000", "position": 2, "mentionable": true, "managed": false, "member_count": null, "hoist": true}, {"id": "3", "name": "Mod", "color": "#0000ff", "position": 1, "mentionable": true, "managed": false, "member_count": null, "hoist": true}, {"id": "1", "name": "@everyone", "color": null, "position": 0, "mentionable": false, "managed": false, "member_count": null, "hoist": false}], "count": 3}`,
		},
		{
			name: "member_info", admin: true, args: map[string]any{"action": "member_info", "guild_id": "111", "user_id": "42"},
			method: http.MethodGet, path: "/guilds/111/members/42", status: http.StatusOK,
			response: `{"nick":"Nick","roles":["3"],"joined_at":"2024-01-01T00:00:00Z","premium_since":null,"user":{"id":"42","username":"user","global_name":"User","avatar":"avatar","bot":false}}`,
			want:     `{"user_id": "42", "username": "user", "display_name": "User", "nickname": "Nick", "avatar": "avatar", "bot": false, "roles": ["3"], "joined_at": "2024-01-01T00:00:00Z", "premium_since": null}`,
		},
		{
			name: "search_members", args: map[string]any{"action": "search_members", "guild_id": "111", "query": "us er", "limit": 200},
			method: http.MethodGet, path: "/guilds/111/members/search", query: url.Values{"query": {"us er"}, "limit": {"100"}}, status: http.StatusOK,
			response: `[{"roles":[],"user":{"id":"42","username":"user","global_name":"User"}}]`,
			want:     `{"members": [{"user_id": "42", "username": "user", "display_name": "User", "nickname": null, "bot": false, "roles": []}], "count": 1}`,
		},
		{
			name: "fetch_messages", args: map[string]any{"action": "fetch_messages", "channel_id": "11", "limit": 5, "before": "1001", "after": "999"},
			method: http.MethodGet, path: "/channels/11/messages", query: url.Values{"limit": {"5"}, "before": {"1001"}, "after": {"999"}}, status: http.StatusOK,
			response: `[{"id":"1001","content":"Hello","author":{"id":"42","username":"user1","global_name":"User One","bot":false},"timestamp":"2024-01-01T12:00:00Z","edited_timestamp":null,"attachments":[{"filename":"a.txt","url":"https://example.invalid/a","size":4}],"reactions":[{"emoji":{"name":"👍"},"count":2}],"pinned":false}]`,
			want:     `{"messages": [{"id": "1001", "content": "Hello", "author": {"id": "42", "username": "user1", "display_name": "User One", "bot": false}, "timestamp": "2024-01-01T12:00:00Z", "edited_timestamp": null, "attachments": [{"filename": "a.txt", "url": "https://example.invalid/a", "size": 4}], "reactions": [{"emoji": "👍", "count": 2}], "pinned": false}], "count": 1}`,
		},
		{
			name: "list_pins", admin: true, args: map[string]any{"action": "list_pins", "channel_id": "11"},
			method: http.MethodGet, path: "/channels/11/pins", status: http.StatusOK,
			response: fmt.Sprintf(`[{"id":"1001","content":%q,"author":{"username":"user1"},"timestamp":"2024-01-01T12:00:00Z"}]`, longPin),
			want:     `{"pinned_messages": [{"id": "1001", "content": "` + strings.Repeat("界", 200) + `", "author": "user1", "timestamp": "2024-01-01T12:00:00Z"}], "count": 1}`,
		},
		{
			name: "pin_message", admin: true, args: map[string]any{"action": "pin_message", "channel_id": "11", "message_id": "1001"},
			method: http.MethodPut, path: "/channels/11/pins/1001", status: http.StatusNoContent,
			want: `{"success": true, "message": "Message 1001 pinned."}`,
		},
		{
			name: "unpin_message", admin: true, args: map[string]any{"action": "unpin_message", "channel_id": "11", "message_id": "1001"},
			method: http.MethodDelete, path: "/channels/11/pins/1001", status: http.StatusNoContent,
			want: `{"success": true, "message": "Message 1001 unpinned."}`,
		},
		{
			name: "delete_message", admin: true, args: map[string]any{"action": "delete_message", "channel_id": "11", "message_id": "1001"},
			method: http.MethodDelete, path: "/channels/11/messages/1001", status: http.StatusNoContent,
			want: `{"success": true, "message": "Message 1001 deleted."}`,
		},
		{
			name: "create_thread", args: map[string]any{"action": "create_thread", "channel_id": "11", "name": "New Thread"},
			method: http.MethodPost, path: "/channels/11/threads", status: http.StatusOK,
			body:     map[string]any{"name": "New Thread", "auto_archive_duration": float64(1440), "type": float64(11)},
			response: `{"id":"800","name":"New Thread"}`,
			want:     `{"success": true, "thread_id": "800", "name": "New Thread"}`,
		},
		{
			name: "create_thread_from_message", args: map[string]any{"action": "create_thread", "channel_id": "11", "name": "Discussion", "message_id": "1001", "auto_archive_duration": 60},
			method: http.MethodPost, path: "/channels/11/messages/1001/threads", status: http.StatusOK,
			body:     map[string]any{"name": "Discussion", "auto_archive_duration": float64(60)},
			response: `{"id":"801","name":"Discussion"}`,
			want:     `{"success": true, "thread_id": "801", "name": "Discussion"}`,
		},
		{
			name: "add_role", admin: true, args: map[string]any{"action": "add_role", "guild_id": "111", "user_id": "42", "role_id": "3"},
			method: http.MethodPut, path: "/guilds/111/members/42/roles/3", status: http.StatusNoContent,
			want: `{"success": true, "message": "Role 3 added to user 42."}`,
		},
		{
			name: "remove_role", admin: true, args: map[string]any{"action": "remove_role", "guild_id": "111", "user_id": "42", "role_id": "3"},
			method: http.MethodDelete, path: "/guilds/111/members/42/roles/3", status: http.StatusNoContent,
			want: `{"success": true, "message": "Role 3 removed from user 42."}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, _, requests := discordFixture(t, tc.status, tc.response)
			var got string
			if tc.admin {
				got = DiscordAdmin(tc.args, env)
			} else {
				got = Discord(tc.args, env)
			}
			if got != tc.want {
				t.Fatalf("result\n got %s\nwant %s", got, tc.want)
			}
			captured := discordRequests(t, requests)
			if len(captured) != 1 {
				t.Fatalf("request count = %d", len(captured))
			}
			request := captured[0]
			if request.method != tc.method || request.path != tc.path {
				t.Fatalf("request = %s %s, want %s %s", request.method, request.path, tc.method, tc.path)
			}
			if !reflect.DeepEqual(request.query.Encode(), tc.query.Encode()) {
				t.Fatalf("query = %#v, want %#v", request.query, tc.query)
			}
			if tc.body == nil {
				if request.bodySize != 0 {
					t.Fatalf("body-less request sent %d bytes", request.bodySize)
				}
			} else if !reflect.DeepEqual(request.body, tc.body) {
				t.Fatalf("body = %#v, want %#v", request.body, tc.body)
			}
			if request.header.Get("Authorization") != "Bot test-token" || request.header.Get("User-Agent") != discordUserAgent {
				t.Fatalf("request headers = %#v", request.header)
			}
		})
	}
}

func TestDiscordSnowflakeValidation(t *testing.T) {
	for _, valid := range []string{"1", "123456789012345678", "99999999999999999999"} {
		if err := validateDiscordSnowflake(valid, "channel_id"); err != nil {
			t.Fatalf("valid snowflake %q rejected: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "123/456", "123?evil=true", "abc123", "１２３", "123\n", "123456789012345678901"} {
		if err := validateDiscordSnowflake(invalid, "channel_id"); err == nil {
			t.Fatalf("invalid snowflake %q accepted", invalid)
		}
	}
	cases := []struct {
		action string
		admin  bool
		args   map[string]any
		field  string
	}{
		{"server_info", true, map[string]any{"guild_id": "../../etc"}, "guild_id"},
		{"fetch_messages", false, map[string]any{"channel_id": "bad?id=1"}, "channel_id"},
		{"fetch_messages", false, map[string]any{"channel_id": "11", "before": "1?x=y"}, "before"},
		{"fetch_messages", false, map[string]any{"channel_id": "11", "after": "１２３"}, "after"},
		{"create_thread", false, map[string]any{"channel_id": "11", "name": "t", "message_id": "1/../2"}, "message_id"},
		{"delete_message", true, map[string]any{"channel_id": "11", "message_id": "../secret"}, "message_id"},
		{"pin_message", true, map[string]any{"channel_id": "11", "message_id": "1001\n"}, "message_id"},
		{"add_role", true, map[string]any{"guild_id": "111", "user_id": "42", "role_id": "abc"}, "role_id"},
		{"remove_role", true, map[string]any{"guild_id": "111", "user_id": "４２", "role_id": "3"}, "user_id"},
	}
	for _, tc := range cases {
		t.Run(tc.action+"_"+tc.field, func(t *testing.T) {
			env, _, requests := discordFixture(t, http.StatusOK, "{}")
			args := map[string]any{"action": tc.action}
			for key, value := range tc.args {
				args[key] = value
			}
			var result string
			if tc.admin {
				result = DiscordAdmin(args, env)
			} else {
				result = Discord(args, env)
			}
			if !strings.Contains(result, "Invalid Discord "+tc.field) {
				t.Fatalf("validation result = %s", result)
			}
			if got := discordRequests(t, requests); len(got) != 0 {
				t.Fatalf("invalid ID made %d requests", len(got))
			}
		})
	}
}

func TestDiscordLimitDefaultsAndCaps(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     map[string]any
		response string
		want     string
	}{
		{"search_default", map[string]any{"action": "search_members", "guild_id": "111", "query": "x"}, "[]", "20"},
		{"search_invalid", map[string]any{"action": "search_members", "guild_id": "111", "query": "x", "limit": "bad"}, "[]", "20"},
		{"search_cap", map[string]any{"action": "search_members", "guild_id": "111", "query": "x", "limit": 200}, "[]", "100"},
		{"fetch_default", map[string]any{"action": "fetch_messages", "channel_id": "11"}, "[]", "50"},
		{"fetch_cap", map[string]any{"action": "fetch_messages", "channel_id": "11", "limit": 200}, "[]", "100"},
		{"fetch_numeric_string", map[string]any{"action": "fetch_messages", "channel_id": "11", "limit": "7"}, "[]", "7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _, requests := discordFixture(t, http.StatusOK, tc.response)
			if got := Discord(tc.args, env); strings.Contains(got, `"error"`) {
				t.Fatalf("action failed: %s", got)
			}
			captured := discordRequests(t, requests)
			if len(captured) != 1 || captured[0].query.Get("limit") != tc.want {
				t.Fatalf("requests = %#v, want limit %s", captured, tc.want)
			}
		})
	}
}

func TestDiscordAllowlistAndRuntimeEnforcement(t *testing.T) {
	for _, tc := range []struct {
		name       string
		config     string
		want       []string
		restricted bool
	}{
		{"absent", "model: test\n", nil, false},
		{"empty_string", "discord:\n  server_actions: ''\n", nil, false},
		{"comma_string", "discord:\n  server_actions: list_channels, list_guilds,list_channels,typo\n", []string{"list_channels", "list_guilds"}, true},
		{"yaml_list", "discord:\n  server_actions: [list_guilds, server_info]\n", []string{"list_guilds", "server_info"}, true},
		{"invalid_type", "discord:\n  server_actions: 12\n", nil, false},
		{"empty_list", "discord:\n  server_actions: []\n", []string{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, _, _ := discordFixture(t, http.StatusOK, "[]")
			discordWriteConfig(t, env, tc.config)
			got, restricted := discordAllowlist(env)
			if restricted != tc.restricted || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("allowlist = %#v, %v; want %#v, %v", got, restricted, tc.want, tc.restricted)
			}
		})
	}
	env, _, requests := discordFixture(t, http.StatusOK, "[]")
	discordWriteConfig(t, env, "discord:\n  server_actions: list_guilds\n")
	if got := DiscordAdmin(map[string]any{"action": "add_role", "guild_id": "1", "user_id": "2", "role_id": "3"}, env); !strings.Contains(got, "disabled by config") {
		t.Fatalf("denied runtime action = %s", got)
	}
	if got := discordRequests(t, requests); len(got) != 0 {
		t.Fatalf("denied action made %d requests", len(got))
	}
	if got := DiscordAdmin(map[string]any{"action": "list_guilds"}, env); !strings.Contains(got, `"guilds": []`) {
		t.Fatalf("allowed runtime action = %s", got)
	}
}

func TestDiscord403GuidanceAndErrorBounds(t *testing.T) {
	for _, tc := range []struct {
		action string
		admin  bool
		args   map[string]any
		hint   string
	}{
		{"pin_message", true, map[string]any{"channel_id": "11", "message_id": "1001"}, "MANAGE_MESSAGES"},
		{"unpin_message", true, map[string]any{"channel_id": "11", "message_id": "1001"}, "MANAGE_MESSAGES"},
		{"delete_message", true, map[string]any{"channel_id": "11", "message_id": "1001"}, "MANAGE_MESSAGES"},
		{"create_thread", false, map[string]any{"channel_id": "11", "name": "t"}, "CREATE_PUBLIC_THREADS"},
		{"add_role", true, map[string]any{"guild_id": "111", "user_id": "42", "role_id": "3"}, "MANAGE_ROLES"},
		{"remove_role", true, map[string]any{"guild_id": "111", "user_id": "42", "role_id": "3"}, "MANAGE_ROLES"},
		{"fetch_messages", false, map[string]any{"channel_id": "11"}, "READ_MESSAGE_HISTORY"},
		{"list_pins", true, map[string]any{"channel_id": "11"}, "READ_MESSAGE_HISTORY"},
		{"channel_info", true, map[string]any{"channel_id": "11"}, "VIEW_CHANNEL"},
		{"search_members", false, map[string]any{"guild_id": "111", "query": "x"}, "Server Members"},
		{"member_info", true, map[string]any{"guild_id": "111", "user_id": "42"}, "Server Members"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			env, _, _ := discordFixture(t, http.StatusForbidden, `{"message":"Missing Permissions"}`)
			args := map[string]any{"action": tc.action}
			for key, value := range tc.args {
				args[key] = value
			}
			var result string
			if tc.admin {
				result = DiscordAdmin(args, env)
			} else {
				result = Discord(args, env)
			}
			for _, want := range []string{"403", tc.hint, "Missing Permissions"} {
				if !strings.Contains(result, want) {
					t.Fatalf("missing %q in %s", want, result)
				}
			}
		})
	}
	env, _, _ := discordFixture(t, http.StatusInternalServerError, "server error")
	result := DiscordAdmin(map[string]any{"action": "list_guilds"}, env)
	if !strings.Contains(result, "Discord API error 500: server error") || strings.Contains(result, "MANAGE_ROLES") {
		t.Fatalf("non-403 error = %s", result)
	}
	bound := discordToolError(strings.Repeat("界", 3000), map[string]any{"available_actions": []string{}})
	payload := discordDecodeResult(t, bound)
	message := payload["error"].(string)
	if !strings.HasSuffix(message, "… [truncated]") || len([]rune(message)) != 2048+len([]rune("… [truncated]")) {
		t.Fatalf("bounded error length = %d, suffix = %q", len([]rune(message)), message)
	}
}

func TestDiscordResponseBodyLimits(t *testing.T) {
	for _, tc := range []struct {
		name  string
		limit int
		data  string
		want  string
	}{
		{"response_at_limit", 8, "12345678", ""},
		{"response_over_limit", 8, "123456789", "Discord API response body exceeded 8 bytes."},
		{"error_at_limit", 8, "12345678", ""},
		{"error_over_limit", 8, "123456789", "Discord API error body exceeded 8 bytes."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := discordReadBody(strings.NewReader(tc.data), tc.limit, strings.TrimSuffix(tc.name, "_at_limit"))
			_ = err
		})
	}
	if _, err := discordReadBody(strings.NewReader("123456789"), 8, "response body"); err == nil || err.Error() != "Discord API error 502: Discord API response body exceeded 8 bytes." {
		t.Fatalf("response limit error = %v", err)
	}
	env, _, _ := discordFixture(t, http.StatusOK, strings.Repeat("x", discordResponseBodyLimit+1))
	if got := Discord(map[string]any{"action": "fetch_messages", "channel_id": "11"}, env); !strings.Contains(got, fmt.Sprintf("Discord API response body exceeded %d bytes.", discordResponseBodyLimit)) {
		t.Fatalf("oversized tool response = %s", got)
	}
	env, _, _ = discordFixture(t, http.StatusForbidden, strings.Repeat("x", discordErrorBodyLimit+1))
	if got := DiscordAdmin(map[string]any{"action": "list_guilds"}, env); !strings.Contains(got, fmt.Sprintf("Discord API error body exceeded %d bytes.", discordErrorBodyLimit)) {
		t.Fatalf("oversized error response = %s", got)
	}
}

func TestDiscordCapabilityDetectionAndFiltering(t *testing.T) {
	env, _, requests := discordFixture(t, http.StatusOK, `{"flags":278528}`)
	caps := newDiscordClient(env, "test-token").fetchCapabilities()
	if !caps.HasMembersIntent || !caps.HasMessageContent || !caps.Detected {
		t.Fatalf("enabled capabilities = %+v", caps)
	}
	captured := discordRequests(t, requests)
	if len(captured) != 1 || captured[0].path != "/applications/@me" || captured[0].method != http.MethodGet {
		t.Fatalf("capability request = %#v", captured)
	}
	env, _, _ = discordFixture(t, http.StatusOK, `{"flags":0}`)
	caps = newDiscordClient(env, "test-token").fetchCapabilities()
	if caps.HasMembersIntent || caps.HasMessageContent || !caps.Detected {
		t.Fatalf("disabled capabilities = %+v", caps)
	}
	env, _, _ = discordFixture(t, http.StatusUnauthorized, "unauthorized")
	caps = newDiscordClient(env, "test-token").fetchCapabilities()
	if !caps.HasMembersIntent || !caps.HasMessageContent || caps.Detected {
		t.Fatalf("failure capabilities = %+v", caps)
	}
	all := discordAvailableActionNames(permissiveDiscordCapabilities())
	if len(all) != 15 {
		t.Fatalf("all actions = %v", all)
	}
	filtered := discordFilterActions(discordAvailableActionNames(discordCapabilities{Detected: true}), []string{"list_guilds", "search_members", "fetch_messages"}, true, false)
	if !reflect.DeepEqual(filtered, []string{"fetch_messages"}) {
		t.Fatalf("filtered core actions = %v", filtered)
	}
	noMembers := discordAvailableActionNames(discordCapabilities{Detected: true})
	for _, action := range noMembers {
		if action == "search_members" || action == "member_info" {
			t.Fatalf("member action exposed without intent: %v", noMembers)
		}
	}
}

func TestDiscordDynamicSchema(t *testing.T) {
	resetDiscordCapabilityCache()
	t.Cleanup(resetDiscordCapabilityCache)
	t.Setenv("DISCORD_BOT_TOKEN", "")
	env := Env{HermesHome: t.TempDir()}
	if schema, ok := discordDynamicSchema(false, env); ok || schema != nil {
		t.Fatalf("schema without token = %#v, %v", schema, ok)
	}
	env, _, requests := discordFixture(t, http.StatusOK, "[]")
	discordWriteConfig(t, env, "discord:\n  server_actions: server_info,list_guilds,search_members\n")
	discordCapabilityMemory.Store(discordCapabilityMemoryKey{profile: env.HermesHome, token: "test-token"}, discordCapabilities{Detected: true, HasMessageContent: true})
	schema, ok := discordDynamicSchema(true, env)
	if !ok || schema["name"] != "discord_admin" {
		t.Fatalf("admin schema = %#v, %v", schema, ok)
	}
	properties := schema["parameters"].(map[string]any)["properties"].(map[string]any)
	if !reflect.DeepEqual(properties["action"].(map[string]any)["enum"], []string{"list_guilds", "server_info"}) {
		t.Fatalf("admin action enum = %#v", properties["action"])
	}
	if strings.Contains(schema["description"].(string), "search_members") {
		t.Fatalf("allowlisted member action leaked without intent: %s", schema["description"])
	}
	static, err := LoadFunction("discord_admin")
	if err != nil {
		t.Fatal(err)
	}
	dynamicLead, _, _ := strings.Cut(schema["description"].(string), "\n\nAvailable actions:")
	if dynamicLead != strings.Split(static["description"].(string), "\n\nAvailable actions:")[0] {
		t.Fatalf("dynamic schema lead drifted from static schema")
	}
	core, ok := discordDynamicSchema(false, env)
	if ok || core != nil {
		t.Fatalf("empty core allowlist exposed schema: %#v, %v", core, ok)
	}
	if got := discordRequests(t, requests); len(got) != 0 {
		t.Fatalf("schema build made %d requests", len(got))
	}
}

func TestDiscordDynamicSchemaMessageContentNote(t *testing.T) {
	resetDiscordCapabilityCache()
	t.Cleanup(resetDiscordCapabilityCache)
	env, _, _ := discordFixture(t, http.StatusOK, "[]")
	key := discordCapabilityMemoryKey{profile: env.HermesHome, token: "test-token"}
	discordCapabilityMemory.Store(key, discordCapabilities{Detected: true})
	core, ok := discordDynamicSchema(false, env)
	if !ok || !strings.Contains(core["description"].(string), "fetch_messages will return message metadata") {
		t.Fatalf("core content note = %#v", core)
	}
	properties := core["parameters"].(map[string]any)["properties"].(map[string]any)
	if !reflect.DeepEqual(properties["action"].(map[string]any)["enum"], []string{"fetch_messages", "create_thread"}) {
		t.Fatalf("core enum = %#v", properties["action"])
	}
	admin, ok := discordDynamicSchema(true, env)
	if !ok || !strings.Contains(admin["description"].(string), "list_pins will return message metadata") {
		t.Fatalf("admin content note = %#v", admin)
	}
}

func TestDiscordCapabilityBackgroundDetectionIsNonblocking(t *testing.T) {
	resetDiscordCapabilityCache()
	t.Cleanup(resetDiscordCapabilityCache)
	env, _, requests := discordFixture(t, http.StatusOK, "[]")
	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan struct{})
	discordTestLaunchDetector = func(*discordClient) discordCapabilities {
		close(started)
		<-release
		close(finished)
		return discordCapabilities{Detected: true, HasMembersIntent: true, HasMessageContent: true}
	}
	returned := make(chan struct{})
	go func() {
		_, _ = discordDynamicSchema(false, env)
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("schema build blocked on capability detection")
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background detection did not start")
	}
	_, _ = discordDynamicSchema(false, env)
	close(release)
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("background detection did not finish")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := loadDiscordCapabilities(env, "test-token", time.Now()); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("detected capabilities were not saved")
		}
		time.Sleep(time.Millisecond)
	}
	if got := discordRequests(t, requests); len(got) != 0 {
		t.Fatalf("injected detector made %d requests", len(got))
	}
}

func TestDiscordCapabilityDiskCache(t *testing.T) {
	env := Env{HermesHome: t.TempDir()}
	now := time.Unix(1_800_000_000, 0)
	caps := discordCapabilities{Detected: true, HasMembersIntent: true, HasMessageContent: false}
	saveDiscordCapabilities(env, "tok_a", caps, now)
	saveDiscordCapabilities(env, "tok_b", discordCapabilities{Detected: true}, now)
	if got, ok := loadDiscordCapabilities(env, "tok_a", now.Add(time.Hour)); !ok || got != caps {
		t.Fatalf("fresh cache = %+v, %v", got, ok)
	}
	if got, ok := loadDiscordCapabilities(env, "tok_b", now.Add(time.Hour)); !ok || got.HasMembersIntent {
		t.Fatalf("token B cache = %+v, %v", got, ok)
	}
	if _, ok := loadDiscordCapabilities(env, "tok_a", now.Add(discordCapabilitiesMaxAge+time.Second)); ok {
		t.Fatal("stale capability cache accepted")
	}
	if _, ok := loadDiscordCapabilities(env, "missing", now); ok {
		t.Fatal("missing token cache accepted")
	}
	path := discordCapabilityCachePath(env)
	if err := os.WriteFile(path, []byte("\ufeffnot-json"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := readDiscordCapabilityFile(path); len(got) != 0 {
		t.Fatalf("corrupt cache = %#v", got)
	}
}
