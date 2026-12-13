package tuigateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// kanban.run is reserved for a dispatcher holding a native owner ticket.
// The untrusted payload can identify an existing claim but cannot supply
// model credentials, workspace, command, tool list, or prompt text.
func (c Conn) kanbanRun(id any, p map[string]any) any {
	if !c.LocalOperator || c.OwnerCapabilities != nil && !c.OwnerCapabilities["session:create"] {
		return refused(id, "permission_denied", "")
	}
	run, ok := ownerCounter(p["run_id"])
	claim := kanban.WorkerClaim{Board: strOrEmpty(p["board"]), TaskID: strOrEmpty(p["task_id"]), RunID: run, ClaimLock: strOrEmpty(p["claim_lock"]), DB: strOrEmpty(p["db"])}
	if !ok || claim.Board == "" || claim.TaskID == "" || claim.ClaimLock == "" || p["db"] != nil && claim.DB == "" {
		return refused(id, "invalid_params", "")
	}
	if err := claim.CheckPath(); err != nil {
		return refused(id, "invalid_kanban_claim", "")
	}
	a := c.Authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closing || a.ctx.Err() != nil {
		return refused(id, "gateway_draining", "")
	}
	request := claim.RequestID()
	identity, _ := json.Marshal([]string{a.Profile, authorityPrincipal(), request})
	sid := fmt.Sprintf("local-%x", sha256.Sum256(identity))
	board, err := claim.Open()
	if err != nil {
		return refused(id, "invalid_kanban_claim", "")
	}
	defer board.Close()
	ownerDB := store.DefaultPath(a.Profile)
	db, err := store.Open(ownerDB)
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	defer db.Close()
	row, exists, err := db.LookupSession(sid)
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	var plan kanban.WorkerPlan
	if !exists {
		plan, err = claim.Plan(board, a.Profile)
		if err != nil {
			return kanbanClaimError(id, err)
		}
		if t, found := kanban.GetTask(board, claim.TaskID); !found || kanban.RefuseUnresolvedModel(t, plan.Workspace, claim.Board) != nil {
			return refused(id, "invalid_params", "model")
		}
		model := plan.Model
		if model == "" {
			model = defaultModelName()
		}
		row = store.Session{ID: sid, Source: "kanban", CreatedSource: "kanban", CWD: plan.Workspace, Model: model, StartedAt: float64(time.Now().UnixNano()) / 1e9}
	} else if row.Source != "kanban" {
		return refused(id, "permission_denied", "")
	}
	policy := map[string]any{"provider": plan.Provider, "reasoning": plan.Reasoning}
	saved, err := db.ReserveGatewaySession(a.sessionOwner(), row, request, claim.Digest(), policy, false)
	if err != nil || saved != sid {
		return refused(id, "permission_denied", "")
	}
	if err = claim.AdmitOwner(board, sid, ownerDB); err != nil {
		return kanbanClaimError(id, err)
	}
	attached := a.sessionRequest(c.peer, "session.resume", id, map[string]any{"session_id": sid}, false).(rpcResponse)
	if attached.Error != nil {
		return attached
	}
	prior, err := db.GatewayRetry(sid, authorityPrincipal(), request)
	if err == nil {
		return OK(id, map[string]any{"session_id": sid, "receipt": a.receipt(prior)})
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return refused(id, "storage_unavailable", "")
	}
	if exists {
		plan, err = claim.Plan(board, a.Profile)
		if err != nil {
			return kanbanClaimError(id, err)
		}
		if plan.Workspace != row.CWD {
			return refused(id, "stale_kanban_claim", "")
		}
	}
	submission := map[string]any{"input_id": request, "text": "work kanban task " + claim.TaskID}
	response := a.submit(a.sessions[sid], sid, id, submission, a.kanbanRunner(plan)).(rpcResponse)
	if response.Error != nil {
		return response
	}
	return OK(id, map[string]any{"session_id": sid, "receipt": response.Result})
}

func kanbanClaimError(id any, err error) any {
	reason := err.Error()
	switch reason {
	case "stale_kanban_claim", "profile_mismatch", "invalid_kanban_claim":
	default:
		reason = "storage_unavailable"
	}
	return refused(id, reason, "")
}

type kanbanFrame struct {
	Claim kanban.WorkerClaim
	Grant store.KanbanGrant
}

// The gateway remains the lease owner. Pass a restricted grant through the
// child's private stdin, never through a command line, environment or RPC.
func (a *Authority) kanbanRunner(plan kanban.WorkerPlan) admissionRunner {
	return func(ctx context.Context, out, diagnostics io.Writer, opts agent.OneshotOpts, r store.GatewayAdmission) int {
		if plan.MaxRuntime > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, time.Duration(plan.MaxRuntime)*time.Second)
			defer cancel()
		}
		frame := kanbanFrame{Claim: plan.WorkerClaim, Grant: opts.Turn.KanbanGrant(r)}
		data, err := json.Marshal(frame)
		if err != nil {
			return 1
		}
		bin, err := os.Executable()
		if err != nil {
			return 1
		}
		args := a.kanbanWorkerArgv
		if len(args) == 0 {
			args = []string{"kanban", "worker-exec"}
		}
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Stdin = bytes.NewReader(data)
		cmd.Stdout = out
		cmd.Stderr = diagnostics
		cmd.Dir = plan.Workspace
		// Keep the process-level launch environment until the profile overlay
		// is applied below. An empty base would discard the HOME, TMPDIR and
		// delegation contract generated by proc.HermesSubprocessEnv.
		env := proc.HermesSubprocessEnv(nil, false)
		for _, key := range []string{"HERMES_SESSION_SOURCE", "HERMES_SESSION_ID", "HERMES_KANBAN_TASK", "HERMES_KANBAN_BOARD", "HERMES_KANBAN_DB", "HERMES_KANBAN_CLAIM_LOCK", "HERMES_KANBAN_RUN_ID"} {
			delete(env, key)
		}
		profileEnv := dotenv.ParseFile(filepath.Join(a.Profile, ".env"))
		for key := range env {
			_, own := profileEnv[key]
			if !own && (strings.HasPrefix(key, "HERMES_") || strings.HasPrefix(key, "TERMINAL_")) {
				delete(env, key)
			}
		}
		generated := map[string]struct{}{}
		for _, key := range proc.ScratchTmpEnvVars {
			if env[key] != "" {
				generated[key] = struct{}{}
			}
		}
		for key, value := range profileEnv {
			if key == "HOME" || key == "PATH" || strings.Contains(key, "=") {
				continue
			}
			env[key] = value
		}
		// Profile metadata may select another identity, but runtime marks
		// supplied by the launcher belong to this process.
		for key := range maps.Keys(env) {
			if _, supplied := profileEnv[key]; supplied && (strings.HasPrefix(key, "HERMES_") || strings.HasPrefix(key, "TERMINAL_")) {
				delete(env, key)
			}
		}
		for key := range generated {
			if _, supplied := profileEnv[key]; supplied {
				delete(env, key)
			}
		}
		env["HERMES_HOME"] = a.Profile
		env["HERMES_SESSION_SOURCE"] = "kanban"
		env["HERMES_SESSION_ID"] = r.SessionID
		env["HERMES_KANBAN_HOME"] = kanban.Home()
		env["HERMES_KANBAN_TASK"] = plan.TaskID
		env["HERMES_KANBAN_BOARD"] = plan.Board
		env["HERMES_KANBAN_DB"] = plan.DB
		env["HERMES_KANBAN_WORKSPACE"] = plan.Workspace
		env["TERMINAL_CWD"] = plan.Workspace
		env["HERMES_KANBAN_WORKSPACES_ROOT"] = kanban.WorkspacesRoot(plan.Board)
		env["HERMES_KANBAN_ATTACHMENTS_ROOT"] = kanban.AttachmentsRoot(plan.Board)
		env["HERMES_KANBAN_RUN_ID"] = strconv.FormatInt(plan.RunID, 10)
		env["HERMES_KANBAN_CLAIM_LOCK"] = plan.ClaimLock
		env["HERMES_PROFILE"] = plan.Assignee
		env["HERMES_PROFILE_NAME"] = plan.Assignee
		if plan.Tenant != "" {
			env["HERMES_TENANT"] = plan.Tenant
		}
		if plan.Branch != "" {
			env["HERMES_KANBAN_BRANCH"] = plan.Branch
		}
		if plan.Goal {
			env["HERMES_KANBAN_GOAL_MODE"] = "1"
			if plan.GoalMaxTurns > 0 {
				env["HERMES_KANBAN_GOAL_MAX_TURNS"] = strconv.Itoa(plan.GoalMaxTurns)
			}
		}
		cmd.Env = proc.EnvList(env)
		if err := cmd.Run(); err != nil {
			return 1
		}
		return 0
	}
}

func workerPrompt(plan kanban.WorkerPlan) (string, bool) {
	parts := []string{}
	if len(plan.Skills) > 0 {
		entries := skills.Scan(skills.LoadOptsFromConfig(skills.ScanOpts{HermesHome: home.Dir(), Cwd: plan.Workspace, Oneshot: true}))
		for _, name := range plan.Skills {
			for _, skill := range entries {
				if !skill.Visible || !slices.Contains([]string{skill.Name, skill.LoadName, skill.SkillName}, name) {
					continue
				}
				if info, err := os.Lstat(skill.Path); err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
					continue
				}
				if text, err := os.ReadFile(skill.Path); err == nil {
					parts = append(parts, string(text))
					break
				}
			}
		}
		if len(parts) == 0 {
			return "", false
		}
	}
	parts = append(parts, plan.Prompt, "work kanban task "+plan.TaskID)
	return strings.Join(parts, "\n\n"), true
}

// ExecuteKanbanTurn is the private child entry point. It must run only under
// the owner that holds the corresponding live admission and current lease.
func ExecuteKanbanTurn(parent context.Context, input io.Reader, output io.Writer) (code int) {
	var frame kanbanFrame
	if err := json.NewDecoder(io.LimitReader(input, 65536)).Decode(&frame); err != nil {
		return 1
	}
	claim := frame.Claim
	if os.Getenv("HERMES_KANBAN_TASK") != claim.TaskID || os.Getenv("HERMES_KANBAN_RUN_ID") != strconv.FormatInt(claim.RunID, 10) || os.Getenv("HERMES_KANBAN_CLAIM_LOCK") != claim.ClaimLock || os.Getenv("HERMES_KANBAN_DB") != claim.DB || os.Getenv("HERMES_KANBAN_BOARD") != claim.Board {
		return 1
	}
	profile := home.Dir()
	path := store.DefaultPath(profile)
	if !store.Exists(path) {
		return 1
	}
	db, err := store.Open(path)
	if err != nil {
		return 1
	}
	defer db.Close()
	turn, err := db.BorrowKanbanTurn(frame.Grant, claim.RequestID())
	if err != nil {
		return 1
	}
	board, err := claim.Open()
	if err != nil {
		return 1
	}
	defer board.Close()
	plan, err := claim.Plan(board, profile)
	if err != nil {
		return 1
	}
	cwd, err := os.Getwd()
	if err != nil {
		return 1
	}
	actual, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return 1
	}
	expected, err := filepath.EvalSymlinks(plan.Workspace)
	if err != nil || actual != expected {
		return 1
	}
	if err := claim.BindWorker(board, frame.Grant.Session, path); err != nil {
		return 1
	}
	var answer bytes.Buffer
	defer func() {
		text := redact.Force(strings.TrimSuffix(answer.String(), "\n"))
		if err := claim.RecordResult(board, code, text); err != nil {
			code = 1
			return
		}
		if text != "" {
			fmt.Fprintln(output, text)
		}
	}()
	query, ok := workerPrompt(plan)
	if !ok {
		return 1
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if alive, e := kanban.HeartbeatClaim(board, claim.TaskID, claim.ClaimLock, &claim.RunID); e != nil || !alive {
				cancel()
				return
			}
		}
	}()
	defer func() { cancel(); <-done }()
	limit := 0
	if plan.Goal && plan.GoalMaxTurns > 0 {
		limit = plan.GoalMaxTurns
	}
	return agent.RunOneshot(ctx, &answer, io.Discard, agent.OneshotOpts{
		Turn: turn, ResumeID: frame.Grant.Session, Query: query,
		CWD: plan.Workspace, Source: "kanban", ProfileHome: profile,
		Model: plan.Model, Provider: plan.Provider, Reasoning: plan.Reasoning, MaxTurns: limit,
	})
}
