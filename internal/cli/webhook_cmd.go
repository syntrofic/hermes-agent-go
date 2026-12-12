package cli

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/cron"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/webhook"
)

// Official hermes_cli/webhook.py (v0.23.6).
func init() {
	for _, p := range []string{"webhook", "webhook subscribe", "webhook add", "webhook list", "webhook ls",
		"webhook remove", "webhook rm", "webhook test"} {
		Register(p, cmdWebhook)
	}
}

func cmdWebhook(c *Ctx) int {
	sub := strArg(c, "webhook_action")
	if sub == "" {
		fmt.Fprintln(c.Stdout, "Usage: hermes webhook {subscribe|list|remove|test}")
		fmt.Fprintln(c.Stdout, "Run 'hermes webhook --help' for details.")
		return 0
	}
	if !webhook.Enabled() {
		fmt.Fprintln(c.Stdout, webhook.SetupHint())
		return 1
	}
	switch sub {
	case "subscribe", "add":
		return webhookSubscribe(c)
	case "list", "ls":
		return webhookList(c)
	case "remove", "rm":
		return webhookRemove(c)
	case "test":
		return webhookTest(c)
	}
	return 0
}

func tokenURLSafe32() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func splitStrip(s string) []any {
	out := []any{}
	for _, p := range strings.Split(s, ",") {
		out = append(out, strings.TrimSpace(p))
	}
	return out
}

func webhookSubscribe(c *Ctx) int {
	out := c.Stdout
	name := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(strArg(c, "name"))), " ", "-")
	deliver := strArg(c, "deliver")
	if deliver == "" {
		deliver = "log"
	}
	if msg := webhook.SubscribeInputError(name, deliver); msg != "" {
		fmt.Fprintln(out, msg)
		return 1
	}
	subs := webhook.Load()
	expected, isUpdate := subs.M[name]
	existing, _ := expected.(*pyval.Map)
	if existing == nil {
		existing = pyval.NewMap()
	}
	existingGet := func(k string, def any) any {
		if v, ok := existing.M[k]; ok {
			return v
		}
		return def
	}
	var profile any
	if raw, ok := c.Args["route_profile"].(string); !ok {
		profile = existingGet("profile", "default")
	} else {
		canon, err := home.NormalizeProfileName(raw)
		if err == nil {
			err = home.ValidateProfileName(canon)
		}
		if err != nil {
			fmt.Fprintf(out, "Error: %v\n", err)
			return 1
		}
		if !profileExists(canon) {
			fmt.Fprintf(out, "Error: Profile '%s' does not exist.\n", canon)
			return 1
		}
		profile = canon
	}
	existingProfile := existingGet("profile", "default")
	profileChanged := isUpdate && !pyEqualScalar(profile, existingProfile)
	secretArg := strArg(c, "secret")
	if profileChanged && secretArg != "" && pyEqualScalar(secretArg, existing.M["secret"]) {
		fmt.Fprintln(out, "Error: Rebinding a webhook route requires a new HMAC secret. "+
			"Omit --secret to generate one automatically, or provide a different secret.")
		return 1
	}
	var secret any = secretArg
	if secretArg == "" {
		secret = nil
		if !profileChanged {
			secret = existing.M["secret"]
		}
		if !webhook.Truthy(secret) {
			secret = tokenURLSafe32()
		}
	}
	eventsArg := strArg(c, "events")
	events := []any{}
	if eventsArg != "" {
		events = splitStrip(eventsArg)
	}
	skills := []any{}
	if s := strArg(c, "skills"); s != "" {
		skills = splitStrip(s)
	}
	desc := strArg(c, "description")
	if desc == "" {
		desc = "Agent-created subscription: " + name
	}
	route := pyval.NewMap()
	route.Set("description", desc)
	route.Set("events", events)
	route.Set("secret", secret)
	route.Set("prompt", strArg(c, "prompt"))
	route.Set("skills", skills)
	route.Set("deliver", deliver)
	route.Set("profile", profile)
	if sig, ok := c.Args["signature"].(string); ok {
		route.Set("signature", sig)
	} else if !isUpdate {
		route.Set("signature", "generic")
	} else if v, ok := existing.M["signature"]; ok {
		route.Set("signature", v)
	}
	route.Set("created_at", webhook.CreatedAt())

	cronRef := strArg(c, "cron_job")
	if boolArg(c, "deliver_only") {
		if cronRef != "" {
			fmt.Fprintln(out, "Error: --deliver-only and --cron-job are mutually exclusive. "+
				"--deliver-only pushes the rendered template as a message; "+
				"--cron-job fires an existing cron job (which handles its own delivery).")
			return 1
		}
		if deliver == "log" {
			fmt.Fprintln(out, "Error: --deliver-only requires --deliver to be a real target "+
				"(telegram, discord, slack, github_comment, etc.) — not 'log'.")
			return 1
		}
		route.Set("deliver_only", true)
	}
	if boolArg(c, "mirror_to_session") {
		route.Set("mirror_to_session", true)
	}
	if cronRef = strings.TrimSpace(cronRef); cronRef != "" {
		jobHome := home.Dir()
		if p := pyval.Str(profile); p != "default" {
			jobHome = profileDir(p)
		}
		job, err := cron.NewStore(jobHome).Resolve(cronRef)
		if err != nil {
			if strings.HasPrefix(err.Error(), "Job name '") {
				fmt.Fprintf(out, "Error: %v\n", err)
			} else {
				fmt.Fprintf(out, "Error: no cron job matches '%s'. List jobs with: hermes cron list\n", cronRef)
			}
			return 1
		}
		route.Set("cron_job", job.ID)
	}
	if s := strings.TrimSpace(strArg(c, "script")); s != "" {
		route.Set("script", s)
	}
	if chat := strArg(c, "deliver_chat_id"); chat != "" {
		extra := pyval.NewMap()
		extra.Set("chat_id", chat)
		route.Set("deliver_extra", extra)
	}
	published, err := webhook.Replace(name, route, expected, !isUpdate)
	if err != nil {
		var conflict webhook.ErrConflict
		if errors.As(err, &conflict) {
			fmt.Fprintf(out, "Error: %v\n", err)
			return 1
		}
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	route = published
	verb := "Created"
	if isUpdate {
		verb = "Updated"
	}
	fmt.Fprintf(out, "\n  %s webhook subscription: %s\n", verb, name)
	fmt.Fprintf(out, "  URL:    %s\n", webhook.RouteURL(name, route))
	fmt.Fprintf(out, "  Profile: %s\n", pyval.Str(profile))
	fmt.Fprintf(out, "  Secret: %s (full value in %s/%s)\n", config.MaskSecret(pyval.Str(secret)), home.Display(), webhook.SubscriptionsFilename)
	ev := "(all)"
	if len(events) > 0 {
		ss := make([]string, len(events))
		for i, e := range events {
			ss[i] = e.(string)
		}
		ev = strings.Join(ss, ", ")
	}
	fmt.Fprintf(out, "  Events: %s\n", ev)
	sig := "any supported scheme (unpinned)"
	if v, ok := route.M["signature"]; ok {
		sig = pyval.Str(v)
	}
	fmt.Fprintf(out, "  Signature: %s\n", sig)
	fmt.Fprintf(out, "  Deliver: %s\n", pyval.Str(route.M["deliver"]))
	if webhook.Truthy(route.M["deliver_only"]) {
		fmt.Fprintln(out, "  Mode: direct delivery (no agent, zero LLM cost)")
	}
	if webhook.Truthy(route.M["mirror_to_session"]) {
		fmt.Fprintln(out, "  Replies: each delivery is mirrored into the target chat's session")
	}
	if webhook.Truthy(route.M["cron_job"]) {
		fmt.Fprintf(out, "  Mode: cron-job trigger — fires job '%s' on each event\n", pyval.Str(route.M["cron_job"]))
	}
	if p, _ := route.M["prompt"].(string); p != "" {
		preview := p
		if utf8.RuneCountInString(p) > 80 {
			preview = string([]rune(p)[:80]) + "..."
		}
		label := "Prompt"
		if webhook.Truthy(route.M["deliver_only"]) {
			label = "Message"
		}
		fmt.Fprintf(out, "  %s: %s\n", label, preview)
	}
	if webhook.Truthy(route.M["script"]) {
		fmt.Fprintf(out, "  Script: %s\n", pyval.Str(route.M["script"]))
	}
	fmt.Fprintln(out, "\n  Configure your service to POST to the URL above.")
	fmt.Fprintln(out, "  Use the route's stored secret for HMAC-SHA256 signature validation.")
	fmt.Fprintln(out, "  The gateway must be running to receive events (hermes gateway run).")
	fmt.Fprintln(out)
	return 0
}

// pyEqualScalar is Python == for the scalar values compared in _cmd_subscribe.
func pyEqualScalar(a, b any) bool {
	sa, ok1 := a.(string)
	sb, ok2 := b.(string)
	if ok1 && ok2 {
		return sa == sb
	}
	if ok1 != ok2 {
		return false
	}
	return pyval.JSONDumps(a) == pyval.JSONDumps(b)
}

func pyJoinList(v any) string {
	switch x := v.(type) {
	case []any:
		ss := make([]string, len(x))
		for i, e := range x {
			ss[i] = pyval.Str(e)
		}
		return strings.Join(ss, ", ")
	case string:
		return strings.Join(strings.Split(x, ""), ", ")
	}
	return ""
}

func webhookList(c *Ctx) int {
	out := c.Stdout
	subs := webhook.Load()
	if len(subs.Keys) == 0 {
		fmt.Fprintln(out, "  No dynamic webhook subscriptions.")
		fmt.Fprintln(out, "  Create one with: hermes webhook subscribe <name>")
		return 0
	}
	fmt.Fprintf(out, "\n  %d webhook subscription(s):\n\n", len(subs.Keys))
	for _, name := range subs.Keys {
		route, _ := subs.M[name].(*pyval.Map)
		if route == nil {
			route = pyval.NewMap()
		}
		g := func(k string, def any) any {
			if v, ok := route.M[k]; ok {
				return v
			}
			return def
		}
		events := pyJoinList(g("events", []any{}))
		if events == "" {
			events = "(all)"
		}
		deliverV := g("deliver", "log")
		deliver := pyval.Str(deliverV)
		invalid := !webhook.KnownDeliveryTarget(deliverV)
		if invalid {
			deliver += " (INVALID)"
		}
		if webhook.Truthy(route.M["deliver_only"]) {
			deliver += " (direct — no agent)"
		}
		if webhook.Truthy(route.M["cron_job"]) {
			deliver = fmt.Sprintf("cron job '%s'", pyval.Str(route.M["cron_job"]))
		}
		fmt.Fprintf(out, "  ◆ %s\n", name)
		if d := g("description", ""); webhook.Truthy(d) {
			fmt.Fprintf(out, "    %s\n", pyval.Str(d))
		}
		fmt.Fprintf(out, "    URL:     %s\n", webhook.RouteURL(name, route))
		fmt.Fprintf(out, "    Profile: %s\n", pyval.Str(g("profile", "default")))
		fmt.Fprintf(out, "    Events:  %s\n", events)
		fmt.Fprintf(out, "    Deliver: %s\n", deliver)
		if invalid {
			fmt.Fprintf(out, "    Fix:     %s\n", webhook.RepairCommand(name, route))
			fmt.Fprintln(out, "             (subscribe replaces the whole route; adjust the platform and chat ID as needed)")
		}
		if webhook.Truthy(route.M["script"]) {
			fmt.Fprintf(out, "    Script:  %s\n", pyval.Str(route.M["script"]))
		}
		fmt.Fprintln(out)
	}
	return 0
}

func webhookRemove(c *Ctx) int {
	out := c.Stdout
	name := strings.ToLower(strings.TrimSpace(strArg(c, "name")))
	if err := webhook.Remove(name); err != nil {
		if errors.Is(err, webhook.ErrNotFound) {
			fmt.Fprintf(out, "  No subscription named '%s'.\n", name)
			fmt.Fprintln(out, "  Note: Static routes from config.yaml cannot be removed here.")
			return 0
		}
		fmt.Fprintf(c.Stderr, "Error: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "  Removed webhook subscription: %s\n", name)
	return 0
}

func webhookTest(c *Ctx) int {
	out := c.Stdout
	name := strings.ToLower(strings.TrimSpace(strArg(c, "name")))
	subs := webhook.Load()
	routeV, ok := subs.M[name]
	if !ok {
		fmt.Fprintf(out, "  No subscription named '%s'.\n", name)
		return 0
	}
	route, _ := routeV.(*pyval.Map)
	if route == nil {
		route = pyval.NewMap()
	}
	secret := ""
	if v, ok := route.M["secret"]; ok {
		secret = pyval.Str(v)
	}
	u := webhook.RouteURL(name, route)
	payload := strArg(c, "payload")
	if payload == "" {
		payload = webhook.DefaultTestPayload
	}
	headers := webhook.TestSignatureHeaders(route.M["signature"], secret, []byte(payload), time.Now())
	fmt.Fprintf(out, "  Sending test POST to %s\n", u)
	status, body, err := webhook.PostTest(u, []byte(payload), headers)
	if err != nil {
		fmt.Fprintf(out, "  Error: %v\n", err)
		fmt.Fprintln(out, "  Is the gateway running? (hermes gateway run)")
		return 0
	}
	fmt.Fprintf(out, "  Response (%d): %s\n", status, body)
	return 0
}
