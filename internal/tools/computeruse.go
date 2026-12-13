package tools

import (
	"context"
	"runtime"

	"github.com/syntrofic/hermes-agent-go/internal/approvals"
	"github.com/syntrofic/hermes-agent-go/internal/botdesktop"
	"github.com/syntrofic/hermes-agent-go/internal/computeruse"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

var computerUseGet = computeruse.Get

// ComputerUse runs the shared cua-driver backend. The manager is cached per
// session by internal/computeruse and released when the owning chat ends.
func ComputerUse(args map[string]any, env Env) string {
	if !inScope(env, "computer_use") {
		return InvalidNameResult("computer_use", env.ValidNames)
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		return computerUseFailure("capture", "unsupported_platform", "Computer Use is not supported on this platform.")
	}
	profileHome := env.HermesHome
	if profileHome == "" {
		profileHome = env.Home
	}
	tool := computeruse.Tool{
		ProfileHome:  profileHome,
		SessionID:    env.TaskID,
		Approval:     env.ComputerApproval,
		Unrestricted: env.YoloEnabled(),
	}
	if runtime.GOOS == "linux" {
		desktop := botdesktop.New(profileHome)
		if snapshot := desktop.Snapshot(); snapshot["installed"] == true && snapshot["running"] != true {
			ctx := context.Background()
			if err := desktop.Start(ctx); err != nil {
				return computerUseFailure(argString(args, "action", "capture"), "desktop_unavailable", err.Error())
			}
		}
	}
	tool.Get = computerUseGet
	ctx := env.Context
	if ctx == nil {
		ctx = context.Background()
	}
	result := tool.Run(ctx, args)
	return redact.Force(result)
}

// ReleaseComputerUse is called by chat/session teardown so a private driver
// cannot outlive the conversation that started it.
func ReleaseComputerUse(profileHome, sessionID string) bool {
	released := computeruse.Release(profileHome, sessionID)
	ReleaseComputerUseGrants(profileHome, sessionID)
	return released
}

// ReleaseComputerUseGrants is kept separate from driver teardown so callers
// can also clear consent without starting a backend.
func ReleaseComputerUseGrants(profileHome, sessionID string) {
	approvals.Release(profileHome, sessionID)
	computeruse.ResetScreenshotDedup(sessionID)
}

func computerUseFailure(action, code, message string) string {
	return officialJSON(map[string]any{"ok": false, "action": action, "code": code, "error": redact.Force(message)})
}
