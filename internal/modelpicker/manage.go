package modelpicker

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

type Failure struct {
	Code    int
	Message string
}

func SaveKey(root, slug, key string, opt Options) (record, *Failure) {
	slug, key = strings.TrimSpace(slug), strings.TrimSpace(key)
	if slug == "" || key == "" {
		return nil, &Failure{4001, "slug and api_key are required"}
	}
	if home.Managed(root) {
		return nil, &Failure{4006, "managed install — credentials are read-only"}
	}
	spec, ok := Registry(slug)
	if !ok {
		return nil, &Failure{4002, "unknown provider: " + slug}
	}
	if spec.Auth != "api_key" {
		return nil, &Failure{4003, fmt.Sprintf("%s uses %s auth — run `hermes model` to configure", spec.Name, spec.Auth)}
	}
	if len(spec.Env) == 0 {
		return nil, &Failure{4004, "no env var defined for " + spec.Name}
	}
	if IsPreview(key) {
		return nil, &Failure{5034, RejectedPreview}
	}
	env := spec.Env[0]
	ConfigLock.Lock()
	defer ConfigLock.Unlock()
	if err := CheckEnv(root, env, "set"); err != nil {
		return nil, &Failure{5034, err.Error()}
	}
	if _, err := UpdateEnv(root, env, key, false); err != nil {
		return nil, &Failure{5034, "Failed to save credential"}
	}
	inv, err := Load(root, opt)
	if err != nil {
		return nil, &Failure{5034, "Failed to load model options"}
	}
	row := record{"slug": slug, "name": spec.Name, "is_current": false, "models": []string{}, "total_models": 0}
	for _, r := range inv.Payload(opt)["providers"].([]record) {
		if r["slug"] == slug {
			row = maps.Clone(r)
			for _, k := range []string{"capabilities", "featured_models", "pricing", "usage", "limit"} {
				delete(row, k)
			}
			break
		}
	}
	row["authenticated"] = true
	return record{"provider": row}, nil
}

func Disconnect(root, slug string) (record, *Failure) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, &Failure{4001, "slug is required"}
	}
	spec, ok := Registry(slug)
	if !ok {
		spec.Name = slug
	}
	ConfigLock.Lock()
	defer ConfigLock.Unlock()
	failure := &Failure{5035, "Failed to remove credential"}
	for _, file := range []string{"auth.json", "auth.lock", ".env", "config.yaml"} {
		if !regularOrMissing(filepath.Join(root, file)) {
			return nil, failure
		}
	}
	values := dotenv.ParseFile(filepath.Join(root, ".env"))
	keys := []string{}
	for _, key := range spec.Env {
		if err := CheckEnv(root, key, "remove"); err != nil {
			managed := false
			if dir := config.ManagedDir(); dir != "" {
				_, managed = dotenv.ParseFile(filepath.Join(dir, ".env"))[key]
			}
			if managed || values[key] != "" || root == home.Dir() && os.Getenv(key) != "" {
				return nil, &Failure{5035, err.Error()}
			}
			continue
		}
		keys = append(keys, key)
	}
	removed := false
	for _, key := range keys {
		outcome, err := UpdateEnv(root, key, "", true)
		if err != nil {
			return nil, failure
		}
		removed = removed || outcome["found"] == true
	}
	cleared, err := oauth.StoreAt(root, "").ClearProviderAuth(slug)
	if err != nil {
		return nil, failure
	}
	if !removed && !cleared {
		return nil, &Failure{4005, "no credentials found for " + slug}
	}
	return record{"slug": slug, "name": spec.Name, "disconnected": true}, nil
}
