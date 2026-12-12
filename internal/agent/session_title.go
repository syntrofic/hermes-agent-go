package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/provider/anthropicmessages"
	"github.com/syntrofic/hermes-agent-go/internal/provider/bedrockconverse"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/provider/codexresponses"
	"github.com/syntrofic/hermes-agent-go/internal/provider/gemininative"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

// These strings are part of the upstream title_generation wire contract.
const titlePrompt = `You name chat sessions. Given the user's opening message, write a title that lets them find this conversation again in a list.

Rules:
- 3 to 7 words, sentence case (capitalize only the first word and proper nouns).
- Name what the user wants DONE, not that they asked a question.
- Keep technical terms, filenames, numbers, and error codes exact.
- Drop filler words: the, this, my, a, an.
- No trailing punctuation, no quotes, no tool names, no 'Title:' prefix.
- Never answer the message. Name it.
- Always produce something, even for a bare greeting.
__LANGUAGE_RULE__
Good: {"title": "Fix login button on mobile"}
Good: {"title": "Postgres connection pool exhaustion"}
Good: {"title": "Friendly greeting"}
Too vague: {"title": "Code changes"}
Too long: {"title": "Investigate and fix the issue where the login button does not respond on mobile devices"}

Reply with JSON only: {"title": "..."}`

const titleSchema = `{"type":"json_schema","json_schema":{"name":"session_title","strict":true,"schema":{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}}}`

func titleClient(rt provider.Runtime) Completer {
	switch {
	case rt.APIMode == provider.APIModeAnthropic:
		if anthropicmessages.IsOAuthToken(rt.APIKey) {
			return nil
		}
		return &anthropicmessages.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.Native == "gemini":
		return &gemininative.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.APIMode == provider.APIModeResponses:
		return &codexresponses.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	case rt.APIMode == provider.APIModeBedrock:
		return &bedrockconverse.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers, Model: rt.Model}
	default:
		return &chatcompletions.Client{BaseURL: rt.BaseURL, APIKey: rt.APIKey, Headers: rt.Headers}
	}
}

// GenerateTitle performs one auxiliary completion. It never starts an agent
// turn, invokes a tool, or creates a session. Failure preserves the old title.
func GenerateTitle(ctx context.Context, message string) string {
	snippet := titleSnippet(message)
	if snippet == "" {
		return ""
	}
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return ""
	}
	value := func(k string) string {
		v, ok := config.GetNested(cfg, []string{"auxiliary", "title_generation", k})
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(pyval.Str(v))
	}
	switch strings.ToLower(value("enabled")) {
	case "false", "no", "off", "0", "disabled":
		return ""
	}
	route := value("provider")
	if route == "auto" {
		route = ""
	}
	rt, err := provider.Resolve(provider.Input{Requested: route, Model: value("model"), BaseURL: value("base_url"), APIKey: value("api_key")})
	if err != nil {
		return ""
	}
	client := titleClient(rt)
	if client == nil {
		return ""
	}
	timeout, err := strconv.ParseFloat(value("timeout"), 64)
	if err != nil || timeout <= 0 {
		timeout = 30
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout*float64(time.Second)))
	defer cancel()
	rule := "- Write the title in the same language as the user's message."
	if lang := value("language"); lang != "" {
		rule = "- Write the title in " + lang + "."
	}
	n := 512
	output, err := client.Complete(ctx, chatcompletions.Request{
		Model: rt.Model, MaxTokens: &n, ResponseFormat: json.RawMessage(titleSchema),
		Messages: []chatcompletions.Message{
			{Role: "system", Content: strings.Replace(titlePrompt, "__LANGUAGE_RULE__", rule, 1)},
			{Role: "user", Content: snippet},
		},
	})
	if err != nil {
		return ""
	}
	return generatedTitle(output, snippet)
}

var titleContextFooter = regexp.MustCompile(`(?s)\n+--- (?:Context Warnings|Attached Context) ---\n.*`)
var titleAttachment = regexp.MustCompile("(^|[\\s])@(?:file|folder):(?:`[^`\\n]+`|\"[^\"\\n]+\"|'[^'\\n]+'|\\S+)(?::\\d+(?:-\\d+)?)?")

func titleSnippet(text string) string {
	if described := store.SkillDescription(text); described != "" {
		text = described
	}
	text = strings.TrimSpace(text)
	tags := []string{"command-message", "command-name", "command-args", "local-command-caveat", "local-command-stderr", "local-command-stdout", "task-notification", "system-reminder", "ide_opened_file", "ide_selection"}
	for i := 0; i < 2*len(tags); i++ {
		before := text
		for _, tag := range tags {
			open, close := "<"+tag+">", "</"+tag+">"
			if len(text) < len(open) || !strings.EqualFold(text[:len(open)], open) {
				continue
			}
			text = strings.TrimSpace(text[len(open):])
			for pos := 0; pos <= len(text)-len(close); pos++ {
				if !strings.EqualFold(text[pos:pos+len(close)], close) {
					continue
				}
				if after := strings.TrimSpace(text[pos+len(close):]); after != "" {
					text = after
				} else {
					text = strings.TrimSpace(text[:pos])
				}
				break
			}
			break
		}
		if before == text {
			break
		}
	}
	if r := []rune(text); len(r) > 1000 {
		text = string(r[:1000])
	}
	if strings.TrimSpace(titleAttachment.ReplaceAllString(titleContextFooter.ReplaceAllString(text, ""), "")) == "" {
		return ""
	}
	return text
}

var titleField = regexp.MustCompile(`"title"\s*:\s*("(?:[^"\\]|\\.)*")`)
var titleThinkBlock = regexp.MustCompile(`(?is)<(?:think|thinking)>.*?</(?:think|thinking)>`)
var titleAnswerPunct = regexp.MustCompile(`[。!?,]|\.(?:\s|$)`)

func jsonTitle(raw string) (string, bool) {
	var doc struct {
		Title *string `json:"title"`
	}
	if json.Unmarshal([]byte(raw), &doc) == nil && doc.Title != nil {
		return strings.TrimSpace(*doc.Title), true
	}
	if part := titleField.FindStringSubmatch(raw); part != nil {
		var text string
		if json.Unmarshal([]byte(part[1]), &text) != nil {
			text = part[1][1 : len(part[1])-1]
		}
		return strings.TrimSpace(text), true
	}
	return "", false
}

func stripTitlePrefix(text string) string {
	if len(text) >= 6 && strings.EqualFold(text[:6], "title:") {
		return strings.TrimSpace(text[6:])
	}
	return text
}

func titleText(text string) string {
	raw := strings.TrimSpace(text)
	const fence = "```"
	if len(raw) >= 6 && strings.HasPrefix(raw, fence) && strings.HasSuffix(raw, fence) {
		raw = strings.TrimSpace(strings.TrimPrefix(raw[3:len(raw)-3], "json"))
	}
	if title, ok := jsonTitle(raw); ok {
		return title
	}
	if strings.HasPrefix(raw, "{\"") || strings.HasPrefix(raw, "[\"") || strings.HasPrefix(raw, "[{") || strings.HasPrefix(raw, fence) && strings.Count(raw, fence)%2 == 1 {
		return ""
	}
	raw = strings.TrimSpace(titleThinkBlock.ReplaceAllString(raw, ""))
	line, _, _ := strings.Cut(raw, "\n")
	return strings.TrimSpace(strings.Trim(stripTitlePrefix(strings.TrimSpace(line)), "\"'"))
}

func answerShaped(title string) bool {
	text := norm.NFKC.String(title)
	if len(strings.Fields(text)) > 12 {
		return true
	}
	n := 0
	for _, r := range norm.NFC.String(title) {
		if r >= 0x3000 && r <= 0x30ff || r >= 0x3400 && r <= 0x4dbf || r >= 0x4e00 && r <= 0x9fff || r >= 0xac00 && r <= 0xd7af || r >= 0xff01 && r <= 0xff9f || r >= 0x20000 && r <= 0x3134f {
			n++
		}
	}
	return n > 40 || n > 20 && titleAnswerPunct.MatchString(text)
}

func generatedTitle(output chatcompletions.Result, snippet string) string {
	raw := titleText(output.Content)
	if raw == "" {
		for _, fallback := range []string{output.ReasoningContent, output.Reasoning} {
			if title, _ := jsonTitle(fallback); title != "" {
				raw = title
				break
			}
		}
	}
	text := strings.Join(strings.Fields(raw), " ")
	if text == "" || answerShaped(text) {
		return ""
	}
	text = repairTitleEncoding(text, snippet)
	text = strings.TrimRight(stripTitlePrefix(strings.TrimSpace(strings.Trim(text, "\"'"))), ".!,;:")
	if r := []rune(text); len(r) > 80 {
		text = strings.TrimRightFunc(string(r[:77]), unicode.IsSpace) + "..."
	}
	normalized := strings.ToLower(strings.TrimFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) }))
	switch normalized {
	case "fix login button on mobile", "postgres connection pool exhaustion", "code changes":
		return ""
	}
	return text
}

var titleCodePages = []*charmap.Charmap{charmap.Windows1252, charmap.Windows1250, charmap.ISO8859_1, charmap.Windows1253, charmap.Windows1254}

func repairTitleEncoding(text, source string) string {
	if len(text) == utf8.RuneCountInString(text) {
		return text
	}
	typed := map[rune]bool{}
	for _, r := range source {
		if r >= 128 {
			typed[r] = true
			typed[unicode.ToLower(r)] = true
			typed[unicode.ToUpper(r)] = true
		}
	}
	for _, codec := range titleCodePages[:3] {
		fixed, err := codec.NewEncoder().String(text)
		if err != nil || !utf8.ValidString(fixed) || fixed == text {
			continue
		}
		if !strings.ContainsFunc(fixed, func(r rune) bool { return r >= 128 && !typed[r] }) {
			text = fixed
			break
		}
	}
	// Restrict mixed byte-spelling repairs to characters from this opener.
	if len(typed) == 0 {
		return text
	}
	spelled := make(map[rune][]byte)
	for _, codec := range titleCodePages {
		for b := 128; b < 256; b++ {
			r := codec.DecodeByte(byte(b))
			if r == utf8.RuneError {
				continue
			}
			if options := spelled[r]; len(options) == 0 || options[len(options)-1] != byte(b) {
				spelled[r] = append(options, byte(b))
			}
		}
	}
	var buf [4]byte
	var decode func([]rune, int) rune
	decode = func(glyphs []rune, i int) rune {
		if i == len(glyphs) {
			if r, n := utf8.DecodeRune(buf[:i]); n == i && r != utf8.RuneError {
				return r
			}
			return 0
		}
		for _, b := range spelled[glyphs[i]] {
			buf[i] = b
			if r := decode(glyphs, i+1); r != 0 {
				return r
			}
		}
		return 0
	}
	var fixed strings.Builder
	repaired := false
	for r := []rune(text); len(r) > 0; {
		next, n := r[0], 1
		if next >= 128 {
			for size := 2; size <= 4 && size <= len(r); size++ {
				if c := decode(r[:size], 0); typed[c] {
					next, n, repaired = c, size, true
					break
				}
			}
		}
		fixed.WriteRune(next)
		r = r[n:]
	}
	if repaired && strings.ContainsFunc(fixed.String(), func(r rune) bool { return r >= 128 && !typed[r] && (unicode.IsLetter(r) || unicode.IsSymbol(r)) }) {
		return ""
	}
	return fixed.String()
}
