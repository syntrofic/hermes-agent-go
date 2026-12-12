// Package modelpicker shares profile-scoped credential and model selection
// logic between the browser HTTP and terminal JSON-RPC surfaces.
package modelpicker

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"

	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/provider"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// scripts/dump_dashboard_env.py --catalog runs the provider discovery in an
// empty, offline profile. It exports metadata, never a credential value.
//
//go:embed dashboard_env_catalog.json
var dashboardCatalogJSON []byte

var EnvCatalog struct {
	Rows      map[string]map[string]any
	Channels  []string
	Providers map[string][]string
}

func init() {
	if err := json.Unmarshal(dashboardCatalogJSON, &EnvCatalog); err != nil {
		panic(err)
	}
}

const RejectedPreview = "Refusing to save a redacted credential preview; re-enter the full secret to replace it."

var legacyDashboardMask = regexp.MustCompile(`^.{4}\.\.\..{4}$`)

func IsPreview(v string) bool {
	return strings.HasPrefix(v, "«redacted") || v == "***" || legacyDashboardMask.MatchString(v)
}

// CheckEnv prevents a blocked key from reaching the mirrors
// or credential pool, including writes to a managed profile.
func CheckEnv(root, key, action string) error {
	if err := config.ValidateEnvName(key); err != nil {
		return err
	}
	if home.Managed(root) {
		return fmt.Errorf("Cannot %s %s: this installation is managed.", action, key)
	}
	if managed := config.ManagedDir(); managed != "" {
		path := filepath.Join(managed, ".env")
		if _, ok := dotenv.ParseFile(path)[key]; ok {
			return fmt.Errorf("Cannot %s %s: it is managed by your administrator (%s) and cannot be changed.", action, key, path)
		}
	}
	return nil
}

// Remove all old bindings before appending the replacement. A line-oriented
// replacement would treat "KEY=..." inside a multiline value as its own key.
func ReplaceEnv(path, key, value string, remove bool) (bool, error) {
	b, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return false, err
	}
	text, matched := dotenv.WithoutAssignments(dotenv.DecodeBytes(b), []string{key})
	if remove && len(matched) == 0 {
		return false, nil
	}
	if !remove {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += dotenv.FormatAssignment(key, value)
	}
	return len(matched) > 0, dotenv.WriteLines(path, []string{text}, false)
}

// ConfigLock serializes read-modify-write transactions across surfaces.
var ConfigLock sync.Mutex

func regularOrMissing(path string) bool {
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || err == nil && info.Mode().IsRegular()
}

// UpdateEnv requires the caller to hold ConfigLock.
func UpdateEnv(root, key, value string, remove bool) (map[string]any, error) {
	path := filepath.Join(root, ".env")
	for _, name := range []string{".env", "config.yaml", "auth.json", "auth.lock"} {
		if !regularOrMissing(filepath.Join(root, name)) {
			return nil, errors.New("unsafe profile file")
		}
	}
	previous := dotenv.ParseFile(path)[key]
	removed, err := ReplaceEnv(path, key, value, remove)
	if err != nil {
		return nil, err
	}
	touched := []string{}
	if previous != "" && (remove || value != "" && previous != value) {
		touched, err = dashboardScrubMirrors(filepath.Join(root, "config.yaml"), previous, value)
		if err != nil {
			return nil, err
		}
	}
	pruned, owners, err := dashboardSyncPool(root, key, value, remove)
	if err != nil {
		return nil, err
	}
	if !remove {
		return map[string]any{"ok": true, "key": key, "config_updates": touched}, nil
	}
	clearDashboardModelCache(root, owners)
	return map[string]any{"ok": true, "key": key, "removed": removed, "pool_pruned": pruned,
		"providers": owners, "config_scrubbed": touched, "found": removed || len(pruned) > 0 || len(touched) > 0}, nil
}

// Reconcile only credential mirrors of the previous value. In the providers
// namespace "api" is an endpoint address, not a credential.
func dashboardScrubMirrors(path, old, next string) ([]string, error) {
	touched := []string{}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return touched, nil
	}
	if err != nil {
		return nil, err
	}
	raw, err := pyval.FromYAML(data)
	cfg, ok := raw.(*pyval.Map)
	if err != nil || !ok {
		return touched, nil
	}
	fix := func(v any, prefix string, legacy bool) {
		block, ok := v.(*pyval.Map)
		if !ok {
			return
		}
		for _, field := range []string{"api_key", "api"} {
			if !legacy && field == "api" || block.M[field] != old {
				continue
			}
			if next == "" {
				block.Delete(field)
			} else {
				block.Set(field, next)
			}
			touched = append(touched, prefix+"."+field)
		}
	}
	fix(cfg.M["model"], "model", true)
	for _, name := range []string{"auxiliary", "custom_providers", "providers"} {
		switch sections := cfg.M[name].(type) {
		case *pyval.Map:
			for _, id := range sections.Keys {
				fix(sections.M[id], name+"."+id, name != "providers")
			}
		case []any:
			if name == "custom_providers" {
				for i, item := range sections {
					fix(item, name+"."+strconv.Itoa(i), true)
				}
			}
		}
	}
	if len(touched) == 0 {
		return touched, nil
	}
	out, err := config.RoundTripMerge(data, cfg)
	if err != nil {
		return nil, err
	}
	return touched, config.WriteUserConfig(path, out)
}

func dashboardSyncPool(root, key, value string, remove bool) ([]string, []string, error) {
	store := oauth.StoreAt(root, "")
	pruned := []string{}
	owners := append([]string{}, EnvCatalog.Providers[key]...)
	if len(owners) == 0 {
		if _, err := os.Stat(store.Path); !remove || os.IsNotExist(err) {
			return pruned, owners, nil
		}
	}
	source := "env:" + key
	err := store.Update(func(doc *pyval.Map) (bool, error) {
		pool := oauth.Section(doc, "credential_pool")
		if remove {
			for _, name := range slices.Clone(pool.Keys) {
				rows, ok := pool.M[name].([]any)
				if !ok {
					continue
				}
				n := len(rows)
				rows = slices.DeleteFunc(rows, func(v any) bool {
					row, ok := v.(*pyval.Map)
					return ok && row.M["source"] == source
				})
				if len(rows) == n {
					continue
				}
				if len(rows) == 0 {
					pool.Delete(name)
				} else {
					pool.Set(name, rows)
				}
				pruned = append(pruned, name)
				if !slices.Contains(owners, name) {
					owners = append(owners, name)
				}
			}
			slices.Sort(owners)
			return len(pruned) > 0, nil
		}
		if !provider.HasUsableSecret(value) {
			return false, nil
		}
		for _, name := range owners {
			rows, _ := pool.M[name].([]any)
			priority := int64(0)
			var row *pyval.Map
			for _, item := range rows {
				entry, ok := item.(*pyval.Map)
				if !ok {
					continue
				}
				if entry.M["source"] == source {
					row = entry
					break
				}
				if p, ok := entry.M["priority"].(int64); ok && p >= priority {
					priority = p + 1
				}
			}
			if row == nil {
				var id [3]byte
				if _, err := rand.Read(id[:]); err != nil {
					return false, err
				}
				row = pyval.NewMap()
				row.Set("id", hex.EncodeToString(id[:]))
				row.Set("priority", priority)
				row.Set("label", key)
				row.Set("auth_type", "api_key")
				row.Set("source", source)
				row.Set("request_count", int64(0))
				rows = append(rows, row)
			}
			// The value is borrowed from .env. Persist only a fingerprint.
			for _, field := range []string{"api_key", "access_token", "refresh_token", "token"} {
				row.Delete(field)
			}
			row.Set("secret_fingerprint", oauth.FingerprintSecretValue(value))
			pool.Set(name, rows)
		}
		return len(owners) > 0, nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, name := range owners {
		if remove {
			err = store.SuppressCredentialSource(name, source)
		} else {
			_, err = store.UnsuppressCredentialSource(name, source)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	return pruned, owners, nil
}

func clearDashboardModelCache(root string, owners []string) {
	if len(owners) == 0 {
		return
	}
	path := filepath.Join(root, "provider_models_cache.json")
	if !regularOrMissing(path) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	v, err := pyval.FromJSON(data)
	rows, ok := v.(*pyval.Map)
	if err != nil || !ok {
		return
	}
	n := len(rows.Keys)
	for _, name := range owners {
		rows.Delete(strings.ToLower(strings.TrimSpace(name)))
	}
	if len(rows.Keys) != n {
		_ = config.WriteUserConfig(path, []byte(pyval.JSONDumps(rows)))
	}
}
