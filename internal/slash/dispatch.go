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
	// Browser sends classic /browser through the same gateway RPC as the
	// Desktop and interactive TUI. The callback owns connection lifetime.
	Browser func(action, url string) string
	// SlashCommand owns runtime mutations and host operations. The slash
	// layer remains usable by embedders without importing the CLI.
	SlashCommand func(command, args string) Result
	// ResetSession starts a fresh classic-REPL session after a tool-policy
	// change. Nil leaves embedded callers in control of session lifetime.
	ResetSession func() error
	// SetWorkingDirectory moves the session's tools without changing the
	// process working directory of an embedding application.
	SetWorkingDirectory func(string)
	// SetModelRuntime applies a resolved route to subsequent turns. The
	// boolean reports a one-turn override.
	SetModelRuntime func(route ModelRuntime, once bool)
	// AttachImage and ComposePrompt are the classic REPL's attachment and
	// editor callbacks. They return output because embedders may not have a
	// terminal or clipboard.
	AttachImage   func(path string) Result
	PasteImage    func() Result
	ComposePrompt func(initial string) Result
	// ConsumeImages returns the images queued for the next turn. MIME and
	// Base64 mirror provider/chatcompletions.Image without coupling this
	// package to a provider.
	ConsumeImages func() []QueuedImage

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
	ApprovalMode     string // profile-scoped mode mirrored by the active surface
	// SetApprovalMode persists an explicit operator choice through the
	// profile's canonical config writer. Nil keeps tests and embedded users
	// from mutating a profile implicitly.
	SetApprovalMode func(string) (string, error)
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

// QueuedImage is a fully captured attachment for the next agent turn.
type QueuedImage struct {
	MIME   string
	Base64 string
}

// ModelRuntime is the provider-independent portion of a model switch.
type ModelRuntime struct {
	Model, Provider, BaseURL, APIMode, Reasoning string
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
	"pause":      func(args, _ string, e *Env) Result { return textResult(estop.CommandAt(e.hermesHome(), args)) },
	"help":       cmdHelp,
	"quit":       cmdQuit,
	"version":    cmdVersion,
	"profile":    cmdProfile,
	"whoami":     cmdWhoami,
	"yolo":       cmdYolo,
	"compress":   cmdCompress,
	"title":      cmdTitle,
	"tools":      cmdTools,
	"toolsets":   cmdToolsets,
	"model":      cmdModel,
	"memory":     cmdMemory,
	"skills":     cmdSkills,
	"status":     cmdStatus,
	"config":     cmdConfig,
	"history":    cmdHistory,
	"new":        cmdNew,
	"clear":      cmdClear,
	"resume":     cmdResume,
	"context":    cmdContext,
	"usage":      cmdUsage,
	"verbose":    cmdVerbose,
	"timestamps": cmdTimestamps,
	"footer":     cmdFooter,
	"save":       cmdSave,
	"retry":      cmdRetry,
	"undo":       cmdUndo,
	"stop":       cmdStop,
	"agents":     cmdAgents,
	"queue":      cmdQueue,
	"steer":      cmdSteer,
	"copy":       cmdCopy,
	"insights":   cmdInsights,
	"debug":      cmdDebug,
	"browser": func(args, _ string, env *Env) Result {
		fields := strings.Fields(strings.TrimSpace(args))
		action, target := "status", ""
		if len(fields) > 0 {
			action = strings.ToLower(fields[0])
		}
		if len(fields) > 1 {
			target = fields[1]
		}
		if action == "use" {
			return textResult("\nUsage: /browser connect|disconnect|status\n")
		}
		if action != "status" && action != "connect" && action != "disconnect" {
			return textResult("\nUsage: /browser connect|disconnect|status\n")
		}
		if env.Browser == nil {
			return textResult("\nError: /browser is not available in this execution context.\n")
		}
		return textResult(env.Browser(action, target))
	},
	"prompt": func(args, _ string, env *Env) Result {
		if env.ComposePrompt == nil {
			return textResult("Error: /prompt is not available in this execution context.\n")
		}
		return env.ComposePrompt(args)
	},
	"paste": func(_ string, _ string, env *Env) Result {
		if env.PasteImage == nil {
			return textResult("Error: /paste is not available in this execution context.\n")
		}
		return env.PasteImage()
	},
	"image": func(args, _ string, env *Env) Result {
		if env.AttachImage == nil {
			return textResult("Error: /image is not available in this execution context.\n")
		}
		return env.AttachImage(args)
	},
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
	"goal": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /goal is not available in this execution context.\n")
		}
		return env.SlashCommand("goal", args)
	},
	"loop": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /loop is not available in this execution context.\n")
		}
		return env.SlashCommand("loop", args)
	},
	"worktree": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /worktree is not available in this execution context.\n")
		}
		return env.SlashCommand("worktree", args)
	},
	"suggestions": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /suggestions is not available in this execution context.\n")
		}
		return env.SlashCommand("suggestions", args)
	},
	"blueprint": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /blueprint is not available in this execution context.\n")
		}
		return env.SlashCommand("blueprint", args)
	},
	"moa": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /moa is not available in this execution context.\n")
		}
		return env.SlashCommand("moa", args)
	},
	"reload": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /reload is not available in this execution context.\n")
		}
		return env.SlashCommand("reload", args)
	},
	"login": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /login is not available in this execution context.\n")
		}
		return env.SlashCommand("login", args)
	},
	"update": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /update is not available in this execution context.\n")
		}
		return env.SlashCommand("update", args)
	},
	"billing": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /billing is not available in this execution context.\n")
		}
		return env.SlashCommand("billing", args)
	},
	"platforms": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /platforms is not available in this execution context.\n")
		}
		return env.SlashCommand("platforms", args)
	},
	"refine": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /refine is not available in this execution context.\n")
		}
		return env.SlashCommand("refine", args)
	},
	"review": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /review is not available in this execution context.\n")
		}
		return env.SlashCommand("review", args)
	},
	"palette": func(args, _ string, env *Env) Result {
		if env.SlashCommand == nil {
			return textResult("Error: /palette is not available in this execution context.\n")
		}
		return env.SlashCommand("palette", args)
	},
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
