package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func init() { Register("auth upgrade", cmdAuthUpgrade) }

func holdsNousAccount(state *pyval.Map) bool {
	if state == nil || len(state.Keys) == 0 || authString(state, "auth_method") == "anonymous" {
		return false
	}
	if marker, ok := state.M["last_auth_error"].(*pyval.Map); ok && pyTruthy(marker.M["relogin_required"]) && authString(state, "access_token") == "" && authString(state, "refresh_token") == "" {
		return false
	}
	// A device grant lasts 30 days. The last three days are its warning window.
	if started, err := time.Parse(time.RFC3339, authString(state, "grant_obtained_at")); err == nil && time.Since(started) >= 27*24*time.Hour {
		return false
	}
	return true
}

func cmdAuthUpgrade(c *Ctx) int {
	state, err := oauth.DefaultStore().ProviderState("nous")
	if err != nil {
		return authFailure(c, err)
	}
	if holdsNousAccount(state) {
		lines, err := drainGuestHandoffs(state)
		if err != nil {
			return authFailure(c, err)
		}
		fmt.Fprintln(c.Stdout, "Already signed in.")
		for _, s := range lines {
			fmt.Fprintln(c.Stdout, s)
		}
		return 0
	}
	fmt.Fprintln(c.Stdout, "Sign in with a Nous account to unlock more models and tools.")
	row, state, err := authOAuthLogin(c, "nous")
	if err != nil {
		fmt.Fprintln(c.Stdout, "Sign-in didn't finish. Try again whenever you're ready.")
		return 1
	}
	return saveNousAccount(c, row, state, true)
}

func saveNousAccount(c *Ctx, row, state *pyval.Map, upgrade bool) int {
	var id [3]byte
	if _, err := rand.Read(id[:]); err != nil {
		return authFailure(c, err)
	}
	row.Set("id", hex.EncodeToString(id[:]))
	label := strings.TrimSpace(strArg(c, "label"))
	email, _ := oauth.DecodeJWTClaims(authString(state, "access_token"))["email"].(string)
	if label == "" {
		label = email
	}
	if label == "" {
		label = "nous-oauth-1"
	}
	row.Set("label", label)
	state.Set("label", label)
	priority, move := intPtrArg(c, "priority")
	var total int
	store := oauth.DefaultStore()
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		previous, _ := store.ProviderStateWithSource(doc, "nous")
		if upgrade && holdsNousAccount(previous) {
			return false, errors.New("The signed-in account changed during login. Please try again.")
		}
		pool := oauth.Section(doc, "credential_pool")
		rows, err := authRows(pool, "nous")
		if err != nil {
			return false, err
		}
		rows = slices.DeleteFunc(rows, func(item *pyval.Map) bool {
			return authString(item, "source") == "device_code" || authString(item, "auth_method") == "anonymous"
		})
		slot := len(rows)
		if move {
			slot = max(0, min(slot, *priority))
		}
		rows = slices.Insert(rows, slot, row)
		total = len(rows)
		saved := make([]any, len(rows))
		for i, item := range rows {
			item.Set("priority", int64(i))
			saved[i] = authPersistRow(item, "nous")
		}
		if authString(previous, "auth_method") == "anonymous" && authString(state, "portal_base_url") != authNousPortal {
			return false, errors.New("Free-tier accounts must be upgraded through the Nous Portal.")
		}
		if err := noteGuestReplacement(previous); err != nil {
			return false, err
		}
		pool.Set("nous", saved)
		if sup, ok := doc.M["suppressed_sources"].(*pyval.Map); ok {
			sup.Delete("nous")
		}
		oauth.StoreProviderState(doc, "nous", state, true)
		return true, nil
	})
	if err != nil {
		return authFailure(c, err)
	}
	lines, err := drainGuestHandoffs(state)
	if err != nil {
		fmt.Fprintln(c.Stderr, "The account is saved, but the free-tier apps could not be moved.")
	}
	if upgrade {
		if email != "" {
			fmt.Fprintf(c.Stdout, "Signed in as %s.\n", authPublic(state, email))
		} else {
			fmt.Fprintln(c.Stdout, "Signed in.")
		}
	} else {
		fmt.Fprintf(c.Stdout, "Saved nous OAuth device-code credentials: \"%s\"\n", authLabel(row))
	}
	for _, line := range lines {
		if !upgrade {
			line = "  " + line
		}
		fmt.Fprintln(c.Stdout, line)
	}
	if move {
		printAuthPriority(c, "nous", row, *priority, total, "Placed", "at")
	}
	if err := settleNousRoute(c, state, upgrade); err != nil {
		fmt.Fprintln(c.Stderr, "The account is saved. Run `hermes model` to update the free-tier route.")
	}
	return 0
}

func settleNousRoute(c *Ctx, state *pyval.Map, upgrade bool) error {
	cfg, err := config.LoadUser(home.ConfigPath())
	if err != nil {
		return err
	}
	model, ok := cfg.M["model"].(*pyval.Map)
	if !ok {
		model = pyval.NewMap()
		if def, ok := cfg.M["model"].(string); ok {
			model.Set("default", def)
		}
	}
	def := authString(model, "default")
	if def != "nous/welcome" && provider.Hostname(authString(model, "base_url")) != "welcome-api.nousresearch.com" {
		return nil
	}
	if def == "nous/welcome" {
		// No model recommendation is available offline. The official fallback
		// clears this free-tier-only model to avoid billing it as a paid choice.
		def = ""
		model.Set("default", def)
		model.Delete("model")
	}
	model.Set("provider", "nous")
	model.Set("base_url", authString(state, "inference_base_url"))
	for _, key := range []string{"api_key", "api", "key_env", "api_mode", "headers", "extra_headers"} {
		model.Delete(key)
	}
	if err := config.WriteConfigKeys(home.ConfigPath(), config.KV{Key: "model", Value: model}); err != nil {
		return err
	}
	if upgrade {
		if def == "" {
			fmt.Fprintln(c.Stdout, "No default model is set yet; run `hermes model` to pick one.")
		} else {
			fmt.Fprintln(c.Stdout, "Default model is now "+def+".")
		}
	}
	return nil
}
