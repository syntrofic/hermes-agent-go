package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type sendRequest struct {
	platform, id, thread, token, message string
	home                                 bool
	mentions                             []string
}

var sendEndpoints = map[string]string{
	"telegram":       "https://api.telegram.org",
	"discord":        "https://discord.com/api/v10",
	"slack":          "https://slack.com/api",
	"whatsapp_cloud": "https://graph.facebook.com/v23.0",
}

var sendTokenEnv = map[string]string{
	"telegram": "TELEGRAM_BOT_TOKEN", "discord": "DISCORD_BOT_TOKEN", "slack": "SLACK_BOT_TOKEN", "whatsapp_cloud": "WHATSAPP_CLOUD_ACCESS_TOKEN",
}

var sendChatID = regexp.MustCompile(`^-?[0-9]+$`)
var sendSlackID = regexp.MustCompile(`^[CGDUW][A-Z0-9]{7,}$`)
var sendTelegramUser = regexp.MustCompile(`^@[A-Za-z0-9_]{4,}$`)

func sendUnconfigured(platform, key string, block *pyval.Map) error {
	envState, cfgState, source := "missing", "missing", key+" unset"
	if _, err := os.Stat(home.EnvPath()); err == nil {
		envState = "no " + key
		if _, ok := dotenv.ParseFile(home.EnvPath())[key]; ok {
			envState = key + " present"
		}
	}
	if _, err := os.Stat(home.ConfigPath()); err == nil {
		cfgState = "no platforms." + platform + " block"
		if block != nil {
			cfgState = "platforms." + platform + " has no token"
			if block.M["enabled"] == false {
				cfgState = "platforms." + platform + ".enabled: false"
			}
		}
	}
	if sendEnv(key) != "" {
		source = key + " set"
	}
	return fmt.Errorf("Platform '%s' is not configured. Looked in: %s (%s), %s (%s), environment (%s), external secret sources (none configured).", platform, home.EnvPath(), envState, home.ConfigPath(), cfgState, source)
}

func resolveSendRequest(platform, ref, message string, mentions []string) (*sendRequest, error) {
	r := &sendRequest{platform: platform, message: message, mentions: mentions, home: ref == ""}
	var platformFound bool
	for _, p := range gateway.ConfiguredPlatforms() {
		if p.Name == platform {
			platformFound = true
			break
		}
	}
	if !platformFound {
		return nil, fmt.Errorf("Unknown or unregistered plugin platform: %s", platform)
	}
	if ref != "" {
		id, thread, _ := strings.Cut(ref, ":")
		if platform == "whatsapp" && strings.Contains(ref, "@") {
			id, thread = whatsappJID(ref), ""
		}
		if platform == "slack" && id == "user" {
			id, thread = thread, ""
		}
		if !sendChatID.MatchString(id) && !(platform == "slack" && sendSlackID.MatchString(id)) && !(platform == "telegram" && sendTelegramUser.MatchString(id)) && !(platform == "whatsapp" && strings.Contains(id, "@")) && !(platform == "whatsapp_cloud" && whatsappPhone.MatchString(id)) {
			matched := resolveSendChannel(platform, ref)
			if matched == "" {
				return nil, fmt.Errorf("Could not resolve '%s' on %s. Run `hermes send --list` to see available targets.", ref, platform)
			}
			id, thread, _ = strings.Cut(matched, ":")
		}
		r.id, r.thread = id, thread
	}
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return nil, errors.New("Failed to load gateway config")
	}
	raw, _ := config.GetNested(cfg, []string{"platforms", platform})
	block, _ := raw.(*pyval.Map)
	key := sendTokenEnv[platform]
	if key == "" {
		return nil, fmt.Errorf("Platform '%s' requires its live gateway adapter for delivery.", platform)
	}
	r.token = sendEnv(key)
	if r.token == "" {
		r.token = authString(block, "token")
	}
	if r.token == "" || (block != nil && block.M["enabled"] == false) {
		return nil, sendUnconfigured(platform, key, block)
	}
	if r.home {
		env := strings.ToUpper(platform) + "_HOME_CHANNEL"
		r.id, r.thread, _ = strings.Cut(sendEnv(env), ":")
		if r.id == "" && block != nil {
			switch entry := block.M["home_channel"].(type) {
			case *pyval.Map:
				r.id, r.thread = authString(entry, "chat_id"), authString(entry, "thread_id")
			case string:
				r.id = entry
			}
		}
		if r.id == "" {
			return nil, fmt.Errorf("No home channel set for %s to determine where to send the message. Either specify a channel directly with '%s:CHANNEL_NAME', or set a home channel via: hermes config set %s <channel_id>", platform, platform, env)
		}
	}
	if strings.Contains(message, "MEDIA:") {
		return nil, errors.New("MEDIA attachments require a media-capable gateway adapter. No message was sent.")
	}
	return r, nil
}

func (r *sendRequest) post(path string, body map[string]any) (*pyval.Map, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, errors.New("Invalid message")
	}
	req, err := http.NewRequest(http.MethodPost, sendEndpoints[r.platform]+path, bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("Invalid messaging endpoint")
	}
	req.Header.Set("Content-Type", "application/json")
	switch r.platform {
	case "discord":
		req.Header.Set("Authorization", "Bot "+r.token)
	case "whatsapp_cloud", "slack":
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	client := http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Could not reach %s. Delivery is unconfirmed.", r.platform)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, fmt.Errorf("%s rejected the message (HTTP %d)", r.platform, res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || !json.Valid(data) {
		return nil, errors.New("Invalid message receipt")
	}
	value, _ := pyval.FromJSON(data)
	row, _ := value.(*pyval.Map)
	if row == nil || row.M["error"] != nil || (r.platform == "telegram" || r.platform == "slack") && row.M["ok"] != true {
		return nil, fmt.Errorf("%s did not confirm delivery", r.platform)
	}
	return row, nil
}

func (r *sendRequest) send() (*pyval.Map, error) {
	var path string
	var body map[string]any
	switch r.platform {
	case "telegram":
		path = "/bot" + url.PathEscape(r.token) + "/sendMessage"
		body = map[string]any{"chat_id": r.id, "text": r.message}
		if r.thread != "" {
			n, err := strconv.Atoi(r.thread)
			if err != nil || n < 1 {
				return nil, errors.New("Invalid Telegram thread ID")
			}
			body["message_thread_id"] = n
		}
	case "discord":
		id := r.id
		if r.thread != "" {
			id = r.thread
		}
		if !sendChatID.MatchString(id) {
			return nil, errors.New("Invalid Discord destination")
		}
		path = "/channels/" + id + "/messages"
		body = map[string]any{"content": r.message, "allowed_mentions": map[string]any{"parse": []string{}}}
	case "slack":
		if strings.HasPrefix(r.id, "U") || strings.HasPrefix(r.id, "W") {
			row, err := r.post("/conversations.open", map[string]any{"users": r.id})
			if err != nil {
				return nil, err
			}
			channel, _ := row.M["channel"].(*pyval.Map)
			r.id = authString(channel, "id")
			if !strings.HasPrefix(r.id, "D") {
				return nil, errors.New("Slack did not return a DM conversation")
			}
		}
		path = "/chat.postMessage"
		body = map[string]any{"channel": r.id, "text": r.message}
		if r.thread != "" {
			body["thread_ts"] = r.thread
		}
	case "whatsapp_cloud":
		phone := sendEnv("WHATSAPP_CLOUD_PHONE_NUMBER_ID")
		if !sendChatID.MatchString(phone) {
			return nil, errors.New("Missing or invalid WhatsApp Cloud Phone Number ID")
		}
		path = "/" + phone + "/messages"
		body = map[string]any{"messaging_product": "whatsapp", "to": strings.TrimPrefix(r.id, "+"), "type": "text", "text": map[string]string{"body": r.message}}
	default:
		return nil, errors.New("Unsupported platform transport")
	}
	res, err := r.post(path, body)
	if err != nil {
		return nil, err
	}
	receipt := peerObject("success", true, "platform", r.platform, "chat_id", r.id)
	id := authString(res, "id")
	switch r.platform {
	case "telegram":
		row, _ := res.M["result"].(*pyval.Map)
		id = authString(row, "message_id")
	case "slack":
		id = authString(res, "ts")
	case "whatsapp_cloud":
		rows, _ := res.M["messages"].([]any)
		if len(rows) > 0 {
			row, _ := rows[0].(*pyval.Map)
			id = authString(row, "id")
		}
	}
	if id == "" || strings.Contains(id, r.token) {
		return nil, fmt.Errorf("%s did not return a valid message receipt", r.platform)
	}
	receipt.Set("message_id", id)
	if r.home {
		receipt.Set("note", fmt.Sprintf("Sent to %s home channel (chat_id: %s)", r.platform, r.id))
	}
	return receipt, nil
}
