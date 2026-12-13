package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/nous"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Official hermes_cli/portal_cli.py (v0.23.6). Onboarding shares setup --portal in setup.go.
func init() {
	Register("portal info", cmdPortalInfo)
	Register("portal status", cmdPortalInfo) // back-compat alias
	Register("portal open", cmdPortalOpen)
	Register("portal tools", cmdPortalTools)
}

const (
	portalDefaultURL      = "https://portal.nousresearch.com"
	portalSubscriptionURL = "https://portal.nousresearch.com/manage-subscription"
	portalDocsURL         = "https://hermes-agent.nousresearch.com/docs/user-guide/features/tool-gateway"
	colorMagenta          = "\033[35m"
)

var portalCatalog = []struct{ key, label, partner string }{
	{"web", "Web search & extract", "Nous-managed"},
	{"image_gen", "Image generation", "FAL"},
	{"tts", "Text-to-speech", "OpenAI TTS"},
	{"browser", "Browser automation", "Browser Use"},
	{"modal", "Cloud terminal", "Modal"},
}

func portalColor(text string, codes ...string) string {
	if !config.UseColor() {
		return text
	}
	return strings.Join(codes, "") + text + config.ColorReset
}

func portalHeading(w io.Writer, title string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, portalColor("  "+title, colorMagenta))
	fmt.Fprintln(w, portalColor("  "+strings.Repeat("─", utf8.RuneCountInString(title)), colorMagenta))
}

func portalFeatureState(f nous.Feature, viaNous string) string {
	if f.ManagedByNous {
		return portalColor(viaNous, config.ColorGreen)
	}
	if f.Active {
		if f.CurrentProvider != "" {
			return f.CurrentProvider
		}
		return "active"
	}
	return portalColor("not configured", config.ColorDim)
}

func loadPortalConfig() *pyval.Map {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return pyval.NewMap()
	}
	return cfg
}

func portalSubscriptionFeatures(cfg *pyval.Map) nous.Features {
	account, _ := nous.LoadAccountFromEnv(context.Background(), home.Dir())
	env := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return nous.GetSubscriptionFeatures(cfg, nous.SubscriptionOptions{Account: account, Env: env})
}

func cmdPortalInfo(c *Ctx) int {
	auth := nous.GetAuthStatusLocal()
	cfg := loadPortalConfig()
	portalHeading(c.Stdout, "Nous Portal")
	if auth.FreeTier {
		// FREE_TIER_LABEL / GUEST_MODEL / UPGRADE_HINT — only when free_tier; tests use logged-out.
		fmt.Fprintf(c.Stdout, "  Auth:    %s\n", portalColor("Free tier", config.ColorGreen))
		if auth.InferenceBaseURL != "" {
			fmt.Fprintf(c.Stdout, "  API:     %s\n", auth.InferenceBaseURL)
		}
	} else if auth.LoggedIn {
		fmt.Fprintf(c.Stdout, "  Auth:    %s\n", portalColor("✓ logged in", config.ColorGreen))
		base := auth.PortalBaseURL
		if base == "" {
			base = portalDefaultURL
		}
		fmt.Fprintf(c.Stdout, "  Portal:  %s\n", base)
		if auth.InferenceBaseURL != "" {
			fmt.Fprintf(c.Stdout, "  API:     %s\n", auth.InferenceBaseURL)
		}
	} else {
		fmt.Fprintf(c.Stdout, "  Auth:    %s\n", portalColor("not logged in", config.ColorYellow))
		fmt.Fprintf(c.Stdout, "  Sign up: %s\n", portalSubscriptionURL)
		fmt.Fprintln(c.Stdout, "  Login:   hermes portal")
	}
	model := func() *pyval.Map {
		v, _ := cfg.Get("model")
		m, _ := v.(*pyval.Map)
		return m
	}()
	provider := ""
	if model != nil {
		if v, ok := model.Get("provider"); ok {
			provider = strings.ToLower(strings.TrimSpace(pyval.Str(v)))
		}
	}
	if provider == "nous" {
		fmt.Fprintf(c.Stdout, "  Model:   %s\n", portalColor("✓ using Nous as inference provider", config.ColorGreen))
	} else if provider != "" {
		fmt.Fprintf(c.Stdout, "  Model:   currently %s (switch with `hermes model`)\n", provider)
	}

	portalHeading(c.Stdout, "Tool Gateway")
	feats := portalSubscriptionFeatures(cfg)
	width := 0
	for _, f := range feats.Items {
		if n := utf8.RuneCountInString(f.Label); n > width {
			width = n
		}
	}
	for _, f := range feats.Items {
		fmt.Fprintf(c.Stdout, "  %-*s   %s\n", width, f.Label, portalFeatureState(f, "via Nous Portal"))
	}
	if !auth.LoggedIn && !auth.FreeTier {
		fmt.Fprintln(c.Stdout)
		fmt.Fprintln(c.Stdout, portalColor("  Docs: "+portalDocsURL, config.ColorDim))
	}
	return 0
}

func cmdPortalOpen(c *Ctx) int {
	fmt.Fprintf(c.Stdout, "Opening %s\n", portalSubscriptionURL)
	opened := openBrowser(portalSubscriptionURL)
	if opened {
		return 0
	}
	fmt.Fprintln(c.Stdout)
	fmt.Fprintln(c.Stdout, "Could not launch a browser. Visit the URL above manually.")
	return 1
}

func openBrowser(url string) bool {
	if b := strings.TrimSpace(os.Getenv("BROWSER")); b != "" {
		cmd := exec.Command(b, url)
		cmd.Stdout, cmd.Stderr = nil, nil
		return cmd.Run() == nil
	}
	for _, name := range []string{"xdg-open", "gio"} {
		if _, err := exec.LookPath(name); err != nil {
			continue
		}
		args := []string{url}
		if name == "gio" {
			args = []string{"open", url}
		}
		cmd := exec.Command(name, args...)
		cmd.Stdout, cmd.Stderr = nil, nil
		if cmd.Start() == nil {
			go cmd.Wait()
			return true
		}
	}
	return false
}

func cmdPortalTools(c *Ctx) int {
	cfg := loadPortalConfig()
	feats := portalSubscriptionFeatures(cfg)
	byKey := map[string]nous.Feature{}
	for _, f := range feats.Items {
		byKey[f.Key] = f
	}
	portalHeading(c.Stdout, "Tool Gateway catalog")
	if !feats.NousAuthPresent {
		fmt.Fprintln(c.Stdout, portalColor("  Not logged into Nous Portal — sign in with `hermes portal`.", config.ColorYellow))
		fmt.Fprintln(c.Stdout)
	}
	labelWidth := 0
	for _, row := range portalCatalog {
		if n := utf8.RuneCountInString(row.label); n > labelWidth {
			labelWidth = n
		}
	}
	for _, row := range portalCatalog {
		partner := row.partner
		if row.key == "image_gen" {
			if p := managedImagePartner(cfg); p != "" {
				partner = p
			}
		}
		feat, ok := byKey[row.key]
		state := portalColor("unknown", config.ColorDim)
		if ok {
			state = portalFeatureState(feat, "✓ via Nous Portal")
		}
		fmt.Fprintf(c.Stdout, "  %-*s  partner: %-14s %s\n", labelWidth, row.label, partner, state)
	}
	fmt.Fprintln(c.Stdout)
	fmt.Fprintln(c.Stdout, portalColor("  Manage your subscription: "+portalSubscriptionURL, config.ColorDim))
	fmt.Fprintln(c.Stdout, portalColor("  Docs: "+portalDocsURL, config.ColorDim))
	return 0
}

// managedImagePartner is nous_subscription.managed_image_partner — nil when a direct vendor owns it.
// managedImagePartner mirrors official managed_image_partner; "" means keep the catalog default.
func managedImagePartner(cfg *pyval.Map) string {
	sec := sectionMap(cfg, "image_gen")
	prov, _ := sec.Get("provider")
	var p string
	if s, ok := prov.(string); ok {
		p = strings.ToLower(strings.TrimSpace(s))
	} else if prov != nil {
		p = strings.ToLower(strings.TrimSpace(pyval.Str(prov)))
	}
	if p != "" && p != "nous" {
		return "" // direct vendor owns it
	}
	model, _ := sec.Get("model")
	var m string
	if s, ok := model.(string); ok {
		m = strings.ToLower(strings.TrimSpace(s))
	}
	if strings.HasPrefix(m, "krea") {
		return "Krea"
	}
	if p == "nous" || strings.HasPrefix(m, "fal") {
		return "FAL"
	}
	if p == "nous" {
		return "Nous Portal"
	}
	return "" // None → catalog default
}

func sectionMap(cfg *pyval.Map, key string) *pyval.Map {
	if cfg == nil {
		return pyval.NewMap()
	}
	v, _ := cfg.Get(key)
	if m, ok := v.(*pyval.Map); ok {
		return m
	}
	return pyval.NewMap()
}
