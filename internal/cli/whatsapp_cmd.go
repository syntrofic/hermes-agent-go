package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"golang.org/x/term"
)

func init() {
	Register("whatsapp", cmdWhatsApp)
	Register("whatsapp-cloud", cmdWhatsAppCloud)
}

func whatsappInteractive(c *Ctx, command string) bool {
	if interactive(c) {
		return true
	}
	fmt.Fprint(c.Stderr, strings.Replace(modelRequiresTTY, "hermes model", "hermes "+command, 1))
	return false
}

func whatsappPaired(dir string) bool {
	data, err := os.ReadFile(filepath.Join(dir, "creds.json"))
	if err != nil {
		return false
	}
	v, err := pyval.FromJSON([]byte(strings.TrimPrefix(string(data), "\ufeff")))
	if err != nil {
		return false
	}
	user, _ := config.GetNested(v, []string{"me", "id"})
	id, ok := user.(string)
	return ok && id != ""
}

var whatsappPair = runWhatsAppPair

// Run the separately installed bridge with a clean environment. Only this
// interactive command is allowed to start QR pairing.
func runWhatsAppPair(c *Ctx, dir string) error {
	exe, _ := os.Executable()
	var script string
	for _, base := range []string{filepath.Dir(exe), home.Dir()} {
		path := filepath.Join(base, "scripts", "whatsapp-bridge", "bridge.js")
		if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() {
			script = path
			break
		}
	}
	if script == "" {
		return errors.New("WhatsApp bridge unavailable. Install scripts/whatsapp-bridge with its Node.js dependencies before pairing.")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return errors.New("Node.js is required for WhatsApp pairing.")
	}
	args := []string{script, "--pair-only", "--session", dir}
	if browser := strArg(c, "passkey_browser"); browser != "" {
		args = append(args, "--passkey-browser", browser)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, args...)
	cmd.Dir = filepath.Dir(script)
	cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=" + os.Getenv("PATH"), "TERM=" + os.Getenv("TERM"), "LANG=" + os.Getenv("LANG")}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Stdin, c.Stdout, c.Stderr
	return cmd.Run()
}

func cmdWhatsApp(c *Ctx) int {
	if !whatsappInteractive(c, "whatsapp") {
		return 1
	}
	fmt.Fprint(c.Stdout, "\n☤ WhatsApp Setup\n==================================================\n")
	mode := sendEnv("WHATSAPP_MODE")
	if mode == "" {
		fmt.Fprint(c.Stdout, "\nHow will you use WhatsApp with Hermes?\n\n  1. Separate bot number (recommended)\n  2. Personal number (self-chat)\n")
		choice, ok := authInput(c, "  Choose [1/2]: ")
		if !ok {
			fmt.Fprintln(c.Stdout, "\nSetup cancelled.")
			return 0
		}
		mode = "self-chat"
		if choice == "1" {
			mode = "bot"
		}
		if err := config.SaveEnvValue("WHATSAPP_MODE", mode); err != nil {
			return authFailure(c, err)
		}
	}
	if sendEnv("WHATSAPP_ENABLED") == "true" {
		fmt.Fprintln(c.Stdout, "✓ WhatsApp is already enabled")
	}
	update := sendEnv("WHATSAPP_ALLOWED_USERS") == ""
	if !update {
		update, _ = setupConfirm(c, "Update allowed users?", false)
	}
	if update {
		question := "Your phone number (e.g. 15551234567)"
		if mode == "bot" {
			question = "Phone numbers (comma-separated, or * for anyone)"
		}
		users, ok := setupPrompt(c, question, "")
		if !ok {
			return 1
		}
		if users != "" {
			if err := config.SaveEnvValue("WHATSAPP_ALLOWED_USERS", strings.ReplaceAll(users, " ", "")); err != nil {
				return authFailure(c, err)
			}
		}
	}
	base := filepath.Join(home.Dir(), "whatsapp")
	session := filepath.Join(base, "session")
	if err := os.MkdirAll(base, 0700); err != nil {
		return authFailure(c, err)
	}
	if fi, err := os.Lstat(session); err == nil && !fi.IsDir() {
		return authFailure(c, errors.New("Invalid WhatsApp session directory."))
	}
	if _, err := os.Stat(filepath.Join(session, "creds.json")); err == nil {
		fmt.Fprintln(c.Stdout, "✓ Existing WhatsApp session found")
		replace, _ := setupConfirm(c, "Re-pair? This will replace the existing session.", false)
		if !replace {
			if !whatsappPaired(session) {
				fmt.Fprintln(c.Stdout, "Pairing is incomplete. Run 'hermes whatsapp' again and choose to re-pair.")
				return 0
			}
			if err := config.SaveEnvValue("WHATSAPP_ENABLED", "true"); err != nil {
				return authFailure(c, err)
			}
			fmt.Fprintln(c.Stdout, "\n✓ WhatsApp is configured and paired!\n  Start the gateway with: hermes gateway")
			return 0
		}
	}
	// An interrupted scan must not destroy the previous identity.
	next, err := os.MkdirTemp(base, ".pair-*")
	if err != nil {
		return authFailure(c, err)
	}
	defer os.RemoveAll(next)
	fmt.Fprintln(c.Stdout, "Open WhatsApp on your phone, then scan:\n   Settings → Linked Devices → Link a Device")
	if err := whatsappPair(c, next); err != nil {
		return authFailure(c, err)
	}
	if !whatsappPaired(next) {
		return authFailure(c, errors.New("Pairing may not have completed. Run 'hermes whatsapp' to try again."))
	}
	backup := next + "-old"
	if err := os.Rename(session, backup); err != nil && !os.IsNotExist(err) {
		return authFailure(c, err)
	}
	if err := os.Rename(next, session); err != nil {
		_ = os.Rename(backup, session)
		return authFailure(c, err)
	}
	_ = os.RemoveAll(backup)
	if err := config.SaveEnvValue("WHATSAPP_ENABLED", "true"); err != nil {
		return authFailure(c, err)
	}
	fmt.Fprintln(c.Stdout, "✓ WhatsApp paired successfully!\n\n  Start the gateway with: hermes gateway")
	return 0
}

func whatsappInput(c *Ctx, label string, secret bool) (string, bool) {
	if secret {
		if f, ok := c.Stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
			fmt.Fprint(c.Stdout, label+" (input hidden): ")
			value, err := term.ReadPassword(int(f.Fd()))
			fmt.Fprintln(c.Stdout)
			return strings.TrimSpace(string(value)), err == nil
		}
	}
	return authInput(c, label+": ")
}

func cmdWhatsAppCloud(c *Ctx) int {
	if !whatsappInteractive(c, "whatsapp-cloud") {
		return 1
	}
	fmt.Fprint(c.Stdout, "\n☤ WhatsApp Business Cloud API Setup\n==================================================\n\nCreate a Meta Business app with WhatsApp and configure a public HTTPS webhook.\n")
	if _, ok := authInput(c, "Press Enter to continue, or Ctrl+C to abort... "); !ok {
		return 1
	}
	type item struct {
		key, label, pattern string
		required, secret    bool
	}
	settings := []item{
		{"PHONE_NUMBER_ID", "Phone Number ID (Meta's numeric ID, not a phone number)", "^[0-9]{13,20}$", true, false},
		{"ACCESS_TOKEN", "Access Token", "^EAA[^[:space:]]{97,}$", true, true},
		{"APP_SECRET", "App Secret (32 hex characters)", "^[0-9a-fA-F]{32}$", false, true},
		{"APP_ID", "App ID (optional)", "^[0-9]{13,20}$", false, false},
		{"WABA_ID", "WABA ID (optional)", "^[0-9]{10,25}$", false, false},
	}
	values := make(map[string]string)
	for _, field := range settings {
		key := "WHATSAPP_CLOUD_" + field.key
		current := sendEnv(key)
		label := field.label
		if current != "" {
			label += " (Enter to keep existing)"
		}
		for {
			value, ok := whatsappInput(c, label, field.secret)
			if !ok {
				return 1
			}
			if value == "" {
				if current != "" || !field.required {
					break
				}
				fmt.Fprintln(c.Stderr, field.label+" is required.")
				return 1
			}
			if match, _ := regexp.MatchString(field.pattern, value); !match {
				fmt.Fprintln(c.Stderr, "Invalid "+field.label+". Try again.")
				continue
			}
			values[key] = value
			break
		}
	}
	if values["WHATSAPP_CLOUD_APP_SECRET"] == "" && sendEnv("WHATSAPP_CLOUD_APP_SECRET") == "" {
		fmt.Fprintln(c.Stderr, "Set WHATSAPP_CLOUD_APP_SECRET before receiving signed webhooks.")
	}
	generate := sendEnv("WHATSAPP_CLOUD_VERIFY_TOKEN") == ""
	if !generate {
		generate, _ = setupConfirm(c, "Generate a new verify token?", false)
	}
	if generate {
		raw := make([]byte, 32)
		_, _ = rand.Read(raw)
		values["WHATSAPP_CLOUD_VERIFY_TOKEN"] = base64.RawURLEncoding.EncodeToString(raw)
	}
	users, ok := setupPrompt(c, "Allowed WhatsApp numbers (comma-separated)", sendEnv("WHATSAPP_CLOUD_ALLOWED_USERS"))
	if !ok {
		return 1
	}
	values["WHATSAPP_CLOUD_ALLOWED_USERS"] = strings.ReplaceAll(users, " ", "")
	for _, k := range []string{"PHONE_NUMBER_ID", "ACCESS_TOKEN", "APP_SECRET", "APP_ID", "WABA_ID", "VERIFY_TOKEN", "ALLOWED_USERS"} {
		key := "WHATSAPP_CLOUD_" + k
		if value := values[key]; value != "" {
			if err := config.SaveEnvValue(key, value); err != nil {
				fmt.Fprintln(c.Stderr, "Could not save WhatsApp Cloud configuration.")
				return 1
			}
		}
	}
	fmt.Fprintln(c.Stdout, "✓ WhatsApp Cloud configuration saved.\nSet the public webhook URL in Meta and use WHATSAPP_CLOUD_VERIFY_TOKEN from your profile's .env.\n  Start the gateway with: hermes gateway")
	return 0
}
