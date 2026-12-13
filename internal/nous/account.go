package nous

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
)

// AccountInfo is the normalized subset of the Nous Portal account response
// used by tool-gateway readiness. Unknown entitlement fails closed.
type AccountInfo struct {
	LoggedIn          bool
	PaidServiceAccess *bool
	ToolAccess        *ToolAccess
}

// ToolAccess is the Portal's free tool-pool entitlement.
type ToolAccess struct {
	Enabled  bool
	Coverage map[string]bool
}

// Entitled reports paid access or a live free tool pool.
func (a *AccountInfo) Entitled() bool {
	return a != nil && a.LoggedIn && (a.PaidServiceAccess != nil && *a.PaidServiceAccess || a.ToolAccess != nil && a.ToolAccess.Enabled)
}

// EntitledFor narrows free-pool access to one coverage category. Paid access
// includes every category.
func (a *AccountInfo) EntitledFor(category string) bool {
	if a == nil || !a.LoggedIn {
		return false
	}
	if a.PaidServiceAccess != nil && *a.PaidServiceAccess {
		return true
	}
	return a.ToolAccess != nil && a.ToolAccess.Enabled && category != "" && a.ToolAccess.Coverage[category]
}

// AccountOptions scopes a Portal account lookup to one profile.
type AccountOptions struct {
	Home   string
	Root   string
	Env    map[string]string
	Now    time.Time
	Client *http.Client
}

// LoadAccountForProfile reads the profile's Nous token and asks the Portal for
// its current entitlement. It never refreshes or writes credentials.
func LoadAccountForProfile(ctx context.Context, opt AccountOptions) (*AccountInfo, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if opt.Home == "" {
		return nil, errors.New("profile home is required")
	}
	env := opt.Env
	if env == nil {
		env = dotenv.ParseFile(filepath.Join(opt.Home, ".env"))
	}
	store := oauth.StoreAt(opt.Home, opt.Root)
	doc, err := store.Load()
	if err != nil {
		return nil, err
	}
	state, _ := store.ProviderStateWithSource(doc, "nous")
	if state == nil || strings.TrimSpace(stringValue(state.M["access_token"])) == "" {
		return &AccountInfo{}, nil
	}
	portal := firstAccountValue(env["HERMES_PORTAL_BASE_URL"], env["NOUS_PORTAL_BASE_URL"], stringValue(state.M["portal_base_url"]), oauth.DefaultNousPortalURL)
	u, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(portal, "/")+"/api/oauth/account", nil)
	if err != nil {
		return nil, err
	}
	u.Header.Set("Authorization", "Bearer "+strings.TrimSpace(stringValue(state.M["access_token"])))
	u.Header.Set("Accept", "application/json")
	client := opt.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(u)
	if err != nil {
		return nil, fmt.Errorf("Nous Portal account lookup failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Nous Portal account lookup returned HTTP %d", resp.StatusCode)
	}
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("Nous Portal account lookup returned invalid JSON: %w", err)
	}
	if message, _ := payload["error"].(string); message != "" {
		return nil, errors.New(message)
	}
	info := &AccountInfo{LoggedIn: true}
	if access, ok := payload["paid_service_access"].(map[string]any); ok {
		for _, key := range []string{"allowed", "paid_access"} {
			if value, ok := access[key].(bool); ok {
				info.PaidServiceAccess = &value
				break
			}
		}
	}
	if access, ok := payload["tool_access"].(map[string]any); ok {
		enabled, _ := access["enabled"].(bool)
		coverage := map[string]bool{}
		if values, ok := access["coverage"].(map[string]any); ok {
			for key, value := range values {
				coverage[key], _ = value.(bool)
			}
		}
		info.ToolAccess = &ToolAccess{Enabled: enabled, Coverage: coverage}
	}
	return info, nil
}

// LoadAccountFromEnv is the active-profile variant used by CLI callers.
func LoadAccountFromEnv(ctx context.Context, home string) (*AccountInfo, error) {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			env[key] = value
		}
	}
	return LoadAccountForProfile(ctx, AccountOptions{Home: home, Env: env})
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

func firstAccountValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
