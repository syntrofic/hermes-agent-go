package slash

import (
	"sort"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/estop"
	"github.com/syntrofic/hermes-agent-go/internal/plugins"
)

// Env is the scriptable (non-TUI) slash-command context.
type Env struct {
	LocalDiff         bool
	SessionDiff       func(bool) string
	CheckpointManager *checkpoints.Manager
	Curator           func(string) string
	SessionCWD        func() string
	Journey           func(string) string
	Debug             func(string) string
	CLI               bool
	Profile           string
	HomeDisplay       string
	User              string
	VersionText       string
	InstallDir        string
	InstallMethod     string
	RuntimeLine       string
	Model             string
	Provider          string
	SessionID         string
	Title             string
	MessageCount      int
	HasAgent          bool
	YOLO              bool
	YOLOLocked        bool
	Skills            map[string]string
	ToolNames         []string
	ToolsetNames      []string
	EnabledToolsets   map[string]bool

	// Session typography (/status, /config, /history, /new, /clear, /resume).
	BaseURL       string
	APIKeyDisplay string // already masked, or official "Not set!"; never a raw secret
	TerminalEnv   string
	WorkingDir    string
	TimeoutSec    string // e.g. "180s"
	MaxTurns      string // official turn_limit_label: "unlimited" or a decimal
	Verbose       bool
	SessionStart  string // "YYYY-MM-DD HH:MM:SS"
	ConfigFile    string
	ConfigStatus  string // "(loaded)" / "(not found)"
	Created       string // "YYYY-MM-DD HH:MM"
	LastActivity  string
	Tokens        int
	AgentRunning  bool
	Reasoning     string
	Approvals     string
	Context       string
	// SkipDestructiveConfirm is true when approvals.destructive_slash_confirm is off.
	SkipDestructiveConfirm bool
	ConfirmDestructive     func(command string) bool
	HasSessionDB           bool
	Insights               func(days int, source string) string
	NowUnix                float64 // for relative_time; 0 means time.Now
	History                []HistoryMessage
	Recent                 []RecentSession
	MintSessionID          func() string
	Histories              map[string][]HistoryMessage
	FindSession            func(target string) (RecentSession, bool)

	// P6c display / queue / usage typography. These are session or display
	// state only; they must not loosen approvals or call providers.
	ToolProgressMode string // official default "all"
	ShowTimestamps   bool
	FooterEnabled    bool
	FooterFields     []string
	Queue            []string
	APICalls         int
	InputTokens      int
	OutputTokens     int
	ReasoningTokens  int
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	Compressions     int
	ContextUsed      int
	ContextMax       int
	SessionDuration  string
	ApprovalMode     string // display only; never written by /approvals
	// P12d /voice status (session display only; never probes mic/APIs).
	VoiceMode        bool
	VoiceTTS         bool
	VoiceRecording   bool
	VoiceRecordKey   string // raw voice.record_key; empty → default Ctrl+B
	ReasoningLevel   string
	ReasoningDisplay string
	ReasoningFull    string

	// P14i /plugins glance (fixture/pre-supplied rows only — no discover_plugins).
	PluginRows         []plugins.SlashPluginRow
	BundledPluginCount int
	PluginAutoApply    bool
	PluginCheckHours   float64 // injected check interval for auto-update status read

	// G5 lane 09: classic-REPL display state (seeded from config.yaml by the caller).
	HermesHome      string         // HERMES_HOME for config writes; empty → home.Dir()
	StatusBarHidden bool           // /statusbar toggle (official _status_bar_visible, inverted so zero = visible)
	BatteryVisible  bool           // display.battery
	BusyInputMode   string         // display.busy_input_mode clamped; empty → interrupt
	IndicatorStyle  string         // display.tui_status_indicator; empty → kaomoji
	ReadBattery     func() Battery // nil → ReadBattery (psutil.sensors_battery on Linux)
	Redraw          func()         // REPL repaint hook for /redraw; nil on the line loop

	// Batch 2 session/display state.
	Personality        string // display.personality canonical name ("" = none)
	EphemeralPrompt    string // resolved overlay text (slash layer only until shared: prompt wire)
	ServiceTier        string // agent.service_tier / session; "" = normal
	ActiveSkin         string // display.skin; empty → default
	OnSkinChange       func(string)
	WakeActive         bool
	WakeOut            string // last wake announce buffer
	StartWakeListener  func() bool
	StopWakeListener   func()
	STTReady, TTSReady bool
	ProbeVoice         func() (stt, tts bool)
	PetSlug            string
	PetEnabled         bool
	PetScale           float64
	FetchPetManifest   func() string
	ListInstalledPets  func() []installedPet
}

// HistoryMessage is one conversation row for /history typography.
type HistoryMessage struct {
	Role      string
	Content   string
	ToolCalls int
	Timestamp float64 // unix seconds; 0 means no timestamp suffix
}

// RecentSession is one /resume or empty-/history listing row.
type RecentSession struct {
	ID         string
	Title      string
	Preview    string
	LastActive float64
}

// Result is the dispatch outcome. Output is official typography (no ANSI).
type Result struct {
	HistoryAction, Argument string
	Prompt                  string // Submit through the normal turn path, preserving session state.
	Output                  string
	Exit                    bool
	DeleteSession           bool
	NotSlash                bool
}

const (
	unknownNothingSent = "Unknown command {command} — nothing was sent.{hint}"
	didYouMeanOne      = "Did you mean {suggestion}?"
	typeHelp           = "Type /help for the full list."
	ambiguousCommand   = "Ambiguous command: {command}"
	didYouMeanMany     = "Did you mean: {candidates}?"
	messagingOnly      = "{command} runs in messaging chats (Telegram, Discord, Slack, …), not in the CLI — nothing was sent."
	unimplementedFmt   = "Error: /{name} is not implemented yet in hermes-agent-go."
)

var implemented = map[string]func(args string, raw string, env *Env) Result{
	"branch": func(args, raw string, env *Env) Result {
		if len(env.History) == 0 {
			return textResult("  No conversation to branch — send a message first.")
		}
		return Result{HistoryAction: "branch", Argument: args}
	},
	"rewind": func(args, raw string, env *Env) Result {
		if len(env.History) == 0 {
			fields := strings.Fields(args)
			if len(fields) > 0 && strings.EqualFold(fields[0], "fork") {
				if len(fields) == 1 {
					return textResult("  Usage: /rewind [N | fork N]")
				}
				fields = fields[1:]
			}
			if len(fields) > 1 || len(fields) > 0 && strings.Trim(fields[0], "0123456789") != "" {
				return textResult("  Usage: /rewind [N | fork N]")
			}
			return textResult("  (._.) No earlier prompts to rewind to.")
		}
		return Result{HistoryAction: "rewind", Argument: args}
	},
	"diff":     cmdDiff,
	"rollback": cmdRollback,
	"curator": func(args, _ string, env *Env) Result {
		if args == "" {
			args = "status"
		}
		if env.Curator == nil {
			return textResult("Use hermes curator " + args)
		}
		return Result{Output: env.Curator(args)}
	},
	"journey": func(args, _ string, env *Env) Result {
		if env.Journey == nil {
			return textResult("Use hermes journey " + args)
		}
		return Result{Output: env.Journey(args)}
	},
	"pause":       func(args, _ string, e *Env) Result { return textResult(estop.CommandAt(e.hermesHome(), args)) },
	"help":        cmdHelp,
	"quit":        cmdQuit,
	"version":     cmdVersion,
	"profile":     cmdProfile,
	"whoami":      cmdWhoami,
	"yolo":        cmdYolo,
	"compress":    cmdCompress,
	"title":       cmdTitle,
	"tools":       cmdTools,
	"toolsets":    cmdToolsets,
	"model":       cmdModel,
	"memory":      cmdMemory,
	"skills":      cmdSkills,
	"status":      cmdStatus,
	"config":      cmdConfig,
	"history":     cmdHistory,
	"new":         cmdNew,
	"clear":       cmdClear,
	"resume":      cmdResume,
	"context":     cmdContext,
	"usage":       cmdUsage,
	"verbose":     cmdVerbose,
	"timestamps":  cmdTimestamps,
	"footer":      cmdFooter,
	"save":        cmdSave,
	"retry":       cmdRetry,
	"undo":        cmdUndo,
	"stop":        cmdStop,
	"agents":      cmdAgents,
	"queue":       cmdQueue,
	"steer":       cmdSteer,
	"copy":        cmdCopy,
	"insights":    cmdInsights,
	"debug":       cmdDebug,
	"approvals":   cmdApprovals,
	"bg":          cmdBg,
	"btw":         cmdBtw,
	"reasoning":   cmdReasoning,
	"backup":      cmdBackup,
	"voice":       cmdVoice,
	"plugins":     cmdPlugins,
	"redraw":      cmdRedraw,
	"statusbar":   cmdStatusbar,
	"busy":        cmdBusy,
	"autoprune":   cmdAutoprune,
	"personality": cmdPersonality,
	"fast":        cmdFast,
	"skin":        cmdSkin,
	"wake":        cmdWake,
	"pet":         cmdPet,
	"bundles":     cmdBundles,
	"cron":        cmdCron,
	"kanban":      cmdKanban,
}

// Dispatch runs one slash command against env (CLI surface by default).
// env may be nil; a zero Env with CLI=true is used.
func Dispatch(input string, env *Env) Result {
	if env == nil {
		env = &Env{}
	}
	text := strings.TrimSpace(input)
	if !LooksLikeSlashCommand(text) {
		return Result{NotSlash: true}
	}
	lower := strings.ToLower(text)
	base := firstWord(lower)
	word := strings.TrimPrefix(base, "/")
	if def := Resolve(word); def != nil {
		if def.GatewayOnly {
			return textResult(strings.ReplaceAll(messagingOnly, "{command}", "/"+def.Name))
		}
		if fn, ok := implemented[def.Name]; ok {
			return fn(slashArgs(text), text, env)
		}
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", def.Name))
	}
	if notice := retiredNotice(word); notice != "" {
		return textResult(notice)
	}
	return expandOrUnknown(text, lower, env)
}

func expandOrUnknown(original, lower string, env *Env) Result {
	typed := firstWord(lower)
	known := PrefixNames()
	for name := range env.Skills {
		known = append(known, name)
	}
	// Unique-prefix expansion against built-in COMMANDS + skills.
	var matches []string
	for _, k := range known {
		if strings.HasPrefix(k, typed) {
			matches = append(matches, k)
		}
	}
	if len(matches) > 1 {
		exact := false
		for _, m := range matches {
			if m == typed {
				exact = true
				break
			}
		}
		if exact {
			matches = []string{typed}
		} else {
			minLen := len(matches[0])
			for _, m := range matches[1:] {
				if len(m) < minLen {
					minLen = len(m)
				}
			}
			var shortest []string
			for _, m := range matches {
				if len(m) == minLen {
					shortest = append(shortest, m)
				}
			}
			if len(shortest) == 1 {
				matches = shortest
			} else {
				matches = shortest
			}
		}
	}
	if len(matches) == 1 && matches[0] != typed {
		expanded := matches[0] + original[len(firstWord(strings.TrimSpace(original))):]
		return Dispatch(expanded, env)
	}
	if len(matches) > 1 {
		sort.Strings(matches)
		lead := strings.ReplaceAll(ambiguousCommand, "{command}", lower)
		ptr := strings.ReplaceAll(didYouMeanMany, "{candidates}", strings.Join(matches, ", "))
		return textResult(lead + "\n" + ptr)
	}
	hint := ""
	if close := closeMatches(typed, known, 1, 0.6); len(close) == 1 {
		hint = " " + strings.ReplaceAll(didYouMeanOne, "{suggestion}", close[0])
	}
	lead := strings.NewReplacer("{command}", typed, "{hint}", hint).Replace(unknownNothingSent)
	return textResult(lead + "\n" + typeHelp)
}

func textResult(s string) Result {
	if !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return Result{Output: s}
}
