package egress

import (
	"errors"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// PM and Bitwarden are owned by other components (the PM tool store port and lane 03's
// `secrets bitwarden`). Until they land these hooks report the official "unavailable" outcomes;
// see docs/lanes/10.md (D-10-002, D-10-003).

// PMInstalled is pm.installed_package("iron-proxy").binary ("" when not installed).
var PMInstalled = func() string { return "" }

// PMEnsure is pm.ensure("iron-proxy", explicit=True) followed by installed_package().binary.
var PMEnsure = func() (string, error) {
	return "", errors.New("the PM tool store is not ported to hermes-agent-go yet; put iron-proxy on PATH")
}

// FetchBitwardenSecrets is agent.secret_sources.bitwarden.fetch_bitwarden_secrets with
// cache_ttl_seconds=0, use_cache=False: (secrets, warnings, error).
var FetchBitwardenSecrets = func(accessToken, projectID string) (map[string]string, []string, error) {
	return nil, nil, errors.New("bws binary not available — auto-install failed and `bws` is not on PATH.  Install manually from https://github.com/bitwarden/sdk-sm/releases or re-run `hermes secrets bitwarden setup`.")
}

func pmInstalledBinary() string { return PMInstalled() }

func pmEnsureQuiet() string {
	b, err := PMEnsure()
	if err != nil {
		return ""
	}
	return b
}

// InstallIronProxy is install_iron_proxy.
func InstallIronProxy() (string, error) {
	b, err := PMEnsure()
	if err != nil {
		return "", err
	}
	versionMu.Lock()
	delete(versionCache, b)
	versionMu.Unlock()
	return b, nil
}

func mapStr(m *pyval.Map, k, dflt string) string {
	if m == nil {
		return dflt
	}
	if v, ok := m.Get(k); ok && v != nil {
		return pyval.Str(v)
	}
	return dflt
}

// refreshFromBitwarden is _refresh_secrets_from_bitwarden.
func refreshFromBitwarden(env Env, needed map[string]bool, bw *pyval.Map, parent Env) error {
	allow := false
	if v, ok := bw.Get("allow_env_fallback"); ok {
		allow = truthy(v)
	}
	shortfall := func(msg string) error {
		if !allow {
			return errors.New(msg)
		}
		return nil
	}
	token := parent[mapStr(bw, "access_token_env", bitwardenTokenEnvDf)]
	project := mapStr(bw, "project_id", "")
	if trimSpace(token) == "" || project == "" {
		return shortfall("credential_source=bitwarden but the access-token env or project_id is empty.  Either set both, switch to " +
			"credential_source: env, or set `proxy.allow_env_fallback: true` to opt into the legacy fallback behaviour.")
	}
	secrets, _, err := FetchBitwardenSecrets(trimSpace(token), project)
	if err != nil {
		return err
	}
	var missing []string
	for n := range needed {
		if v, ok := secrets[n]; ok {
			env[n] = v
		} else {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		sortStrings(missing)
		return shortfall("Bitwarden refresh did not return secrets for " + pyval.Repr(toAny(missing)) + ".  Either add the secrets to your BWS project, switch to " +
			"credential_source: env via `hermes egress setup --no-bitwarden`, or set `proxy.allow_env_fallback: true` in " +
			"config.yaml to opt into the legacy host-env fallback.")
	}
	return nil
}
