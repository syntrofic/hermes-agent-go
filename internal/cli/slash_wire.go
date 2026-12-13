package cli

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/slash"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"github.com/syntrofic/hermes-agent-go/internal/version"
	"github.com/syntrofic/hermes-agent-go/internal/voice"
	"golang.org/x/term"
)

// runSlashQuery dispatches a slash-shaped query on an existing scriptable path
// (hermes -z, hermes chat -q, or the non-TTY stdin loop) instead of sending it
// to the model.
func runSlashQuery(c *Ctx, query string, env *slash.Env) int {
	if env == nil {
		env = buildSlashEnv(c)
	}
	res := slash.Dispatch(query, env)
	if res.Prompt != "" {
		return runSessionTurn(c, res.Prompt, "")
	}
	if res.NotSlash {
		return -1
	}
	if res.Output != "" {
		fmt.Fprint(c.Stdout, res.Output)
	}
	if res.Exit {
		return 0
	}
	return 0
}

func stdinIsTTY(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func buildSlashEnv(c *Ctx) *slash.Env {
	env := &slash.Env{CLI: true, Journey: func(args string) string { return slashJourney(c, args) }, Browser: func(action, target string) string { return slashBrowser(c, action, target) }}
	env.LocalDiff = true
	env.Curator = func(args string) string { return slashCurator(c, args) }
	env.Debug = func(args string) string { return slashDebug(c, args) }
	env.SlashCommand = func(command, args string) slash.Result { return slashRuntimeCommand(c, env, command, args) }
	env.Profile = strings.TrimSpace(os.Getenv("HERMES_PROFILE"))
	if env.Profile == "" {
		env.Profile = "default"
	}
	env.HomeDisplay = home.Display()
	env.User = slashUser()
	env.VersionText = version.Line()
	if exe, err := os.Executable(); err == nil {
		env.InstallDir = exe
	}
	env.InstallMethod = "binary"
	env.Model = nsString(c.Args, "model")
	env.BaseURL = nsString(c.Args, "base_url")
	env.ConfigFile = home.ConfigPath()
	if _, err := os.Stat(env.ConfigFile); err == nil {
		env.ConfigStatus = "(loaded)"
	} else {
		env.ConfigStatus = "(not found)"
	}

	cfg, _ := config.Load(home.ConfigPath())
	env.VoiceRecordKey = voice.RecordKeyFromConfig(cfg)
	if env.Model == "" && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"model", "default"}); ok {
			env.Model = strings.TrimSpace(pyval.Str(v))
		} else if v, ok := cfg.Get("model"); ok {
			// Legacy root string model (pre-canonicalize).
			if _, isMap := v.(*pyval.Map); !isMap {
				env.Model = strings.TrimSpace(pyval.Str(v))
			}
		}
	}
	if env.Provider == "" && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"model", "provider"}); ok {
			env.Provider = strings.TrimSpace(pyval.Str(v))
		}
	}
	if env.BaseURL == "" {
		env.BaseURL = strings.TrimSpace(os.Getenv("OPENAI_BASE_URL"))
	}
	if env.BaseURL == "" && cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"model", "base_url"}); ok {
			env.BaseURL = strings.TrimSpace(pyval.Str(v))
		}
	}
	// Mask immediately; the raw key never enters Env.
	env.APIKeyDisplay = maskAPIKeyDisplay(firstNonEmpty(
		nsString(c.Args, "api_key"),
		os.Getenv("OPENAI_API_KEY"),
		os.Getenv("OPENROUTER_API_KEY"),
	))
	env.TerminalEnv = os.Getenv("TERMINAL_ENV")
	if env.TerminalEnv == "" {
		env.TerminalEnv = "local"
	}
	if v := os.Getenv("TERMINAL_CWD"); v != "" {
		env.WorkingDir = v
	} else if wd, err := os.Getwd(); err == nil {
		env.WorkingDir = wd
	}
	env.CheckpointManager = checkpoints.New(home.Dir(), env.WorkingDir, nsBool(c.Args, "checkpoints"))
	timeout := "180"
	if cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"terminal", "timeout"}); ok {
			if s := strings.TrimSpace(pyval.Str(v)); s != "" && s != "None" && s != "null" {
				timeout = s
			}
		}
	}
	if !strings.HasSuffix(timeout, "s") {
		timeout += "s"
	}
	env.TimeoutSec = timeout
	env.MaxTurns = "unlimited"
	if cfg != nil {
		if v, ok := config.GetNested(cfg, []string{"agent", "max_turns"}); ok {
			env.MaxTurns = turnLimitLabel(v)
		}
	}
	if cfg != nil {
		if v, ok := cfg.Get("verbose"); ok {
			env.Verbose = truthy(v)
		}
		if v, ok := config.GetNested(cfg, []string{"approvals", "destructive_slash_confirm"}); ok && isExplicitFalse(v) {
			// Official default is on; only an explicit false disables the gate.
			env.SkipDestructiveConfirm = true
		}
		if v, ok := config.GetNested(cfg, []string{"approvals", "mode"}); ok {
			switch mode := v.(type) {
			case string:
				env.ApprovalMode = strings.ToLower(strings.TrimSpace(mode))
			case bool:
				if !mode {
					env.ApprovalMode = "off"
				}
			}
		}
	}
	if env.ApprovalMode == "" {
		env.ApprovalMode = "smart"
	}
	env.SetApprovalMode = func(mode string) (string, error) {
		if config.IsKeyManaged("approvals.mode") {
			return env.ApprovalMode, fmt.Errorf("Approval mode is managed and cannot be changed.")
		}
		if _, err := config.Load(home.ConfigPath()); err != nil {
			return env.ApprovalMode, err
		}
		if err := config.UpdateUserConfig(home.ConfigPath(), config.KV{Key: "approvals.mode", Value: mode}); err != nil {
			return env.ApprovalMode, err
		}
		afterCfg, err := config.Load(home.ConfigPath())
		if err != nil {
			return env.ApprovalMode, err
		}
		after, _ := config.GetNested(afterCfg, []string{"approvals", "mode"})
		if strings.EqualFold(fmt.Sprint(after), mode) {
			env.ApprovalMode = mode
			return mode, nil
		}
		return env.ApprovalMode, nil
	}
	if nsBool(c.Args, "yolo") || yoloLockedFromEnv() {
		env.YOLO = true
		env.YOLOLocked = true
	}
	fillSlashSessions(env)
	fillSlashPlugins(env, cfg)
	fillSlashDisplay(env, cfg)
	return env
}

// fillSlashDisplay seeds the classic-REPL display state the way HermesCLI.__init__ does
// from CLI_CONFIG["display"] (defaults merged).
func fillSlashDisplay(env *slash.Env, cfg *pyval.Map) {
	env.HermesHome = home.Dir()
	var display *pyval.Map
	if cfg != nil {
		display, _ = cfg.M["display"].(*pyval.Map)
	}
	if display == nil {
		display = pyval.NewMap()
	}
	sb, ok := display.Get("statusbar")
	if !ok {
		sb, ok = display.Get("tui_statusbar")
	}
	env.StatusBarHidden = !slash.StatusBarVisibleFromDisplay(sb, ok)
	if v, ok := display.Get("battery"); ok {
		env.BatteryVisible = slash.PyTruthy(v)
	}
	bim, ok := display.Get("busy_input_mode")
	env.BusyInputMode = slash.BusyInputModeFromConfig(bim, ok)
	if v, ok := display.Get("tui_status_indicator"); ok && v != nil {
		env.IndicatorStyle = pyval.Str(v)
	}
	if v, ok := display.Get("skin"); ok && v != nil {
		if s := strings.TrimSpace(pyval.Str(v)); s != "" {
			env.ActiveSkin = s
		}
	}
	if env.ActiveSkin == "" {
		env.ActiveSkin = "default"
	}
	if v, ok := display.Get("personality"); ok {
		env.Personality = strings.ToLower(strings.TrimSpace(pyval.Str(v)))
		if env.Personality == "none" || env.Personality == "default" || env.Personality == "neutral" {
			env.Personality = ""
		}
	}
	if cfg != nil {
		if a, ok := cfg.M["agent"].(*pyval.Map); ok {
			if v, ok := a.Get("service_tier"); ok && v != nil {
				s := strings.TrimSpace(pyval.Str(v))
				switch strings.ToLower(s) {
				case "", "normal", "none", "null":
					env.ServiceTier = ""
				case "fast":
					env.ServiceTier = "priority"
				default:
					env.ServiceTier = s
				}
			}
		}
	}
	if env.Model == "" && cfg != nil {
		if m, ok := cfg.M["model"].(*pyval.Map); ok {
			if v, ok := m.Get("default"); ok {
				env.Model = strings.TrimSpace(pyval.Str(v))
			}
			if v, ok := m.Get("provider"); ok {
				env.Provider = strings.TrimSpace(pyval.Str(v))
			}
			if env.BaseURL == "" {
				if v, ok := m.Get("base_url"); ok {
					env.BaseURL = strings.TrimSpace(pyval.Str(v))
				}
			}
		} else if v, ok := cfg.Get("model"); ok {
			env.Model = strings.TrimSpace(pyval.Str(v))
		}
	}
}

func yoloLockedFromEnv() bool {
	v := strings.TrimSpace(strings.ToLower(os.Getenv("HERMES_YOLO_MODE")))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func slashUser() string {
	if u := strings.TrimSpace(os.Getenv("USER")); u != "" {
		return u
	}
	if u := strings.TrimSpace(os.Getenv("USERNAME")); u != "" {
		return u
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "?"
}

// maskAPIKeyDisplay is official show_config masking: first 8 + "..." + last 4
// when the value is longer than 12 characters; otherwise "Not set!".
func maskAPIKeyDisplay(key string) string {
	key = strings.TrimSpace(key)
	if len(key) > 12 {
		return key[:8] + "..." + key[len(key)-4:]
	}
	return "Not set!"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func cfgScalar(cfg *pyval.Map, key string) string {
	v, ok := cfg.Get(key)
	if !ok || v == nil {
		return ""
	}
	s := strings.TrimSpace(pyval.Str(v))
	if s == "None" || s == "null" {
		return ""
	}
	return s
}

func turnLimitLabel(v any) string {
	if isNilish(v) {
		return "unlimited"
	}
	switch n := v.(type) {
	case int:
		if n <= 0 {
			return "unlimited"
		}
		return strconv.Itoa(n)
	case int64:
		if n <= 0 {
			return "unlimited"
		}
		return strconv.FormatInt(n, 10)
	case float64:
		if n <= 0 {
			return "unlimited"
		}
		return strconv.FormatInt(int64(n), 10)
	default:
		s := strings.TrimSpace(pyval.Str(v))
		if s == "" || s == "None" || s == "null" || s == "0" || strings.EqualFold(s, "unlimited") {
			return "unlimited"
		}
		return s
	}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	case int, int64, float64:
		return turnLimitLabel(v) != "unlimited" && pyval.Str(v) != "0"
	default:
		s := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	}
}

func isNilish(v any) bool {
	if v == nil {
		return true
	}
	s := strings.TrimSpace(pyval.Str(v))
	return s == "" || s == "None" || s == "null"
}

func isExplicitFalse(v any) bool {
	switch t := v.(type) {
	case bool:
		return !t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "0" || s == "false" || s == "no" || s == "off"
	default:
		s := strings.ToLower(strings.TrimSpace(pyval.Str(v)))
		return s == "0" || s == "false" || s == "no" || s == "off"
	}
}

// fillSlashPlugins binds /plugins glance rows from already-used DiscoverAll
// (same disk scan as `hermes plugins list`). No plugin manager / no apply.
func fillSlashPlugins(env *slash.Env, cfg *pyval.Map) {
	if env == nil {
		return
	}
	homeDir := home.Dir()
	root := plugins.UserPluginsDir(homeDir)
	entries := plugins.DiscoverAll(homeDir)
	enabled := plugins.NameSet(cfg, "plugins", "enabled")
	disabled := plugins.NameSet(cfg, "plugins", "disabled")
	active := plugins.ActiveNames(cfg)
	env.BindPluginRows(entries, enabled, disabled, active, root, nil)
	if cfg == nil {
		return
	}
	if sec, ok := cfg.M["plugins"].(*pyval.Map); ok {
		if v, ok := sec.Get("auto_apply"); ok {
			env.PluginAutoApply = plugins.AutoApplyEnabled(v)
		}
		if v, ok := sec.Get("auto_update_check_hours"); ok {
			env.PluginCheckHours = plugins.CheckIntervalHours(coerceScalar(v))
		}
	}
}

func coerceScalar(v any) any {
	switch x := v.(type) {
	case string, bool, float64, float32, int, int64, nil:
		return x
	default:
		s := strings.TrimSpace(pyval.Str(v))
		if s == "" || s == "None" || s == "null" {
			return nil
		}
		return s
	}
}

func fillSlashSessions(env *slash.Env) {
	path := store.DefaultPath(home.Dir())
	env.Insights = func(days int, source string) string {
		return sessionInsightsText(path, days, source)
	}
	if !store.Exists(path) {
		env.HasSessionDB = false
		return
	}
	db, err := store.Open(path)
	if err != nil {
		env.HasSessionDB = false
		return
	}
	defer db.Close()
	env.HasSessionDB = true
	entries, _, err := db.ListRich(store.ListOpts{Source: "cli", Limit: 10})
	if err == nil {
		for _, e := range entries {
			env.Recent = append(env.Recent, slash.RecentSession{
				ID: e.ID, Title: e.Title, Preview: e.Preview, LastActive: e.LastActive,
			})
			if msgs, err := db.ListMessages(e.ID); err == nil {
				if env.Histories == nil {
					env.Histories = map[string][]slash.HistoryMessage{}
				}
				env.Histories[e.ID] = historyFromStore(msgs)
			}
		}
	}
	env.FindSession = func(target string) (slash.RecentSession, bool) {
		sess, ok := findStoredSession(target)
		if !ok {
			return sess, false
		}
		if env.Histories == nil {
			env.Histories = map[string][]slash.HistoryMessage{}
		}
		if _, have := env.Histories[sess.ID]; !have {
			if msgs, err := loadSessionMessages(sess.ID); err == nil {
				env.Histories[sess.ID] = historyFromStore(msgs)
			}
		}
		return sess, true
	}
}

func historyFromStore(msgs []store.Message) []slash.HistoryMessage {
	out := make([]slash.HistoryMessage, 0, len(msgs))
	for _, m := range msgs {
		h := slash.HistoryMessage{Role: m.Role, Content: m.Content, Timestamp: m.Timestamp}
		if m.ToolCalls != "" && m.ToolCalls != "[]" && m.ToolCalls != "null" {
			// Count top-level JSON array elements roughly; typography only
			// needs a positive count for the official "requested N tool call(s)" line.
			n := strings.Count(m.ToolCalls, `"function"`)
			if n == 0 {
				n = 1
			}
			h.ToolCalls = n
		}
		out = append(out, h)
	}
	return out
}

func loadSessionMessages(id string) ([]store.Message, error) {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		return nil, os.ErrNotExist
	}
	db, err := store.Open(path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.ListMessages(id)
}

func findStoredSession(target string) (slash.RecentSession, bool) {

	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		return slash.RecentSession{}, false
	}
	db, err := store.Open(path)
	if err != nil {
		return slash.RecentSession{}, false
	}
	defer db.Close()
	if s, ok, err := db.GetSession(target); err == nil && ok {
		return slash.RecentSession{ID: s.ID, Title: s.Title}, true
	}
	all, err := db.ListSessions()
	if err != nil {
		return slash.RecentSession{}, false
	}
	var hit *store.Session
	for i := range all {
		if all[i].Title == target {
			if hit != nil {
				return slash.RecentSession{}, false
			}
			hit = &all[i]
		}
	}
	if hit == nil {
		return slash.RecentSession{}, false
	}
	return slash.RecentSession{ID: hit.ID, Title: hit.Title}, true
}
