package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// The number in "auth list" is one-based. Priority itself is zero-based.
// IDs win even when they contain only decimal digits. A digit label must
// never override an index, particularly for destructive operations.
func resolveAuthTarget(rows []*pyval.Map, target string) (int, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return -1, errors.New("No credential target provided.")
	}
	label := -1
	matches := 0
	for i, row := range rows {
		if authString(row, "id") == target {
			return i, nil
		}
		if strings.EqualFold(strings.TrimSpace(authString(row, "label")), target) {
			matches++
			label = i
		}
	}
	if len(target) <= 4300 && strings.Trim(target, "0123456789") == "" {
		if index, err := strconv.Atoi(target); err == nil && index >= 1 && index <= len(rows) {
			return index - 1, nil
		}
		number := strings.TrimLeft(target, "0")
		if number == "" {
			number = "0"
		}
		if matches > 0 {
			return -1, fmt.Errorf("No credential #%s. A credential is labelled \"%s\"; a digit target always means the numbered position, so address it by entry id (see `hermes auth list`).", number, target)
		}
		return -1, fmt.Errorf("No credential #%s.", number)
	}
	switch matches {
	case 0:
		return -1, fmt.Errorf("No credential matching \"%s\".", target)
	case 1:
		return label, nil
	default:
		return -1, fmt.Errorf("Ambiguous credential label \"%s\". Use the numeric index or entry id instead.", target)
	}
}

var authHealthKeys = []string{"last_status", "last_status_at", "last_error_code", "last_error_reason", "last_error_message", "last_error_reset_at"}

func resetAuthRow(row *pyval.Map) {
	for _, k := range authHealthKeys {
		row.Set(k, nil)
	}
	row.Delete("model_cooldowns")
	row.Delete("failure_reason")
	row.Set("status_cleared_at", float64(time.Now().UnixNano())/1e9)
}

func resetAuthRows(rows []*pyval.Map) int {
	n := 0
	for _, row := range rows {
		for _, field := range []string{"last_status", "last_status_at", "last_error_code", "failure_reason", "model_cooldowns"} {
			if pyTruthy(row.M[field]) {
				resetAuthRow(row)
				n++
				break
			}
		}
	}
	return n
}

func authPersistRow(row *pyval.Map, name string) *pyval.Map {
	for _, key := range authHealthKeys {
		if _, ok := row.M[key]; !ok {
			row.Set(key, nil)
		}
	}
	if _, ok := row.M["request_count"]; !ok {
		row.Set("request_count", int64(0))
	}
	if _, ok := row.M["auth_type"]; !ok {
		row.Set("auth_type", "api_key")
	}
	if _, ok := row.M["source"]; !ok {
		row.Set("source", "manual")
	}
	return oauth.SanitizeBorrowedCredentialPayload(row, name)
}

func printAuthPriority(c *Ctx, name string, row *pyval.Map, requested, size int, verb, prep string) {
	priority := authPriority(row)
	fmt.Fprintf(c.Stdout, "%s %s credential \"%s\" %s priority %d (#%d in `hermes auth list %s`)\n", verb, name, authLabel(row), prep, priority, priority+1, name)
	if priority != requested {
		reason := "anthropic keeps manually added credentials ahead of seeded ones"
		if requested < 0 || requested >= size {
			reason = fmt.Sprintf("the pool has %d credentials, so it was clamped", size)
		}
		fmt.Fprintf(c.Stderr, "note: requested priority %d; effective priority is %d because %s.\n", requested, priority, reason)
	}
	if cfg, err := config.LoadUser(home.ConfigPath()); err == nil {
		raw, _ := config.GetNested(cfg, []string{"credential_pool_strategies", name})
		strategy := strings.ToLower(strings.TrimSpace(pyval.Str(raw)))
		switch strategy {
		case "least_used", "round_robin", "random":
			fmt.Fprintf(c.Stderr, "note: %s uses the %s strategy; priority only orders fill_first selection.\n", name, strategy)
		}
	}
}

func cmdAuthPriority(c *Ctx) int { return editAuthPool(c, "priority") }
func cmdAuthRemove(c *Ctx) int   { return editAuthPool(c, "remove") }
func cmdAuthReset(c *Ctx) int    { return editAuthPool(c, "reset") }

// Resolve IDs, labels, and positions after acquiring the auth store lock.
// The loaded rows stay under that lock until the atomic write. A concurrent
// token refresh or another remove cannot be overwritten by a stale snapshot.
func editAuthPool(c *Ctx, action string) int {
	store := oauth.DefaultStore()
	target := strings.TrimSpace(strArg(c, "target"))
	requested := intArg(c, "priority", 0)
	var name string
	snapshot, err := store.ReadCredentialPool()
	if err != nil {
		return authFailure(c, err)
	}
	if err := seedAuthEnv(store, authPoolName(snapshot, strArg(c, "provider"))); err != nil {
		return authFailure(c, err)
	}
	var row *pyval.Map
	var index, size, cleared int
	err = store.Update(func(doc *pyval.Map) (bool, error) {
		pool := oauth.Section(doc, "credential_pool")
		name = authPoolName(pool, strArg(c, "provider"))
		rows, err := authRows(pool, name)
		if err != nil {
			return false, err
		}
		size = len(rows)
		if action == "reset" && target == "" {
			cleared = resetAuthRows(rows)
			if cleared == 0 {
				return false, nil
			}
		} else {
			index, err = resolveAuthTarget(rows, target)
			if err != nil {
				message := err.Error()
				for _, candidate := range rows {
					message = authPublic(candidate, message)
				}
				return false, fmt.Errorf("%s Provider: %s.", message, name)
			}
			row = rows[index]
			switch action {
			case "reset":
				resetAuthRow(row)
			case "remove", "priority":
				rows = slices.Delete(rows, index, index+1)
				if action == "priority" {
					rows = slices.Insert(rows, max(0, min(requested, len(rows))), row)
				}
				for i, r := range rows {
					r.Set("priority", int64(i))
				}
				orderAuthRows(rows, name)
			}
		}
		updated := make([]any, len(rows))
		for i, entry := range rows {
			updated[i] = authPersistRow(entry, name)
		}
		pool.Set(name, updated)
		return true, nil
	})
	if err != nil {
		return authFailure(c, err)
	}
	switch action {
	case "reset":
		if target == "" {
			fmt.Fprintf(c.Stdout, "Reset status on %d %s credentials\n", cleared, name)
		} else {
			fmt.Fprintf(c.Stdout, "Reset status on %s credential #%d (%s)\n", name, index+1, authLabel(row))
		}
	case "priority":
		printAuthPriority(c, name, row, requested, size, "Set", "to")
	case "remove":
		fmt.Fprintf(c.Stdout, "Removed %s credential #%d (%s)\n", name, index+1, authLabel(row))
		if err := cleanAuthSource(c, store, name, authString(row, "source")); err != nil {
			return authFailure(c, err)
		}
	}
	return 0
}

func cleanAuthSource(c *Ctx, store *oauth.Store, name, source string) error {
	key, ok := strings.CutPrefix(source, "env:")
	if !ok || key == "" {
		return nil
	}
	if !dotenv.NameRE.MatchString(key) || !slices.Contains(authCatalog.Providers[authProviderName(name)].Env, key) {
		return errors.New("Invalid credential source.")
	}
	if err := store.SuppressCredentialSource(name, source); err != nil {
		return err
	}
	if canonical := authProviderName(name); canonical != name {
		fmt.Fprintf(c.Stdout, "Left %s in place: %s still reads it.\n", source, canonical)
		return nil
	}
	inShell := os.Getenv(key) != ""
	_, inFile := dotenv.ParseFile(home.EnvPath())[key]
	cleared, err := config.RemoveEnvValue(key)
	if err != nil {
		return err
	}
	if cleared {
		fmt.Fprintf(c.Stdout, "Cleared %s from .env\n", key)
	}
	if inShell && !inFile {
		fmt.Fprintf(c.Stdout, "Note: %s is still set in your shell environment (not in ~/.hermes/.env).\n", key)
		fmt.Fprintln(c.Stdout, "  Unset it there (shell profile, systemd EnvironmentFile, launchd plist, etc.) or it will keep being visible to Hermes.")
		fmt.Fprintf(c.Stdout, "  The pool entry is now suppressed — Hermes will ignore %s until you run `hermes auth add %s`.\n", key, name)
	} else {
		fmt.Fprintf(c.Stdout, "Suppressed env:%s — it will not be re-seeded even if the variable is re-exported later.\n", key)
	}
	return nil
}
