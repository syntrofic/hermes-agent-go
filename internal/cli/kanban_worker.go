package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/tuigateway"
)

func kanbanWorkerMain(argv []string) (int, bool) {
	if len(argv) == 2 && argv[1] == "worker-exec" && os.Getenv("HERMES_SESSION_SOURCE") == "kanban" {
		return tuigateway.ExecuteKanbanTurn(context.Background(), os.Stdin, os.Stdout), true
	}
	if len(argv) != 3 || argv[1] != "worker" || os.Getenv("HERMES_KANBAN_TASK") == "" {
		return 0, false
	}
	return submitKanbanWorker(argv[2], os.Stdout, os.Stderr), true
}

// Only this disposable subprocess strips inherited task identity before it
// asks the profile owner to start. An explicit remote endpoint is never used.
func submitKanbanWorker(id string, out, diagnostics io.Writer) (code int) {
	defer func() { fmt.Fprintf(diagnostics, "\n[kanban-worker-exit] rc=%d\n", code) }()
	reject := func(reason string) int { fmt.Fprintln(diagnostics, "Kanban owner refused:", reason); return 1 }
	if os.Getenv("HERMES_TUI_GATEWAY_URL") != "" {
		return reject("Kanban requires the assigned local profile owner")
	}
	run, err := strconv.ParseInt(os.Getenv("HERMES_KANBAN_RUN_ID"), 10, 64)
	claim := kanban.WorkerClaim{TaskID: id, RunID: run, Board: os.Getenv("HERMES_KANBAN_BOARD"), DB: os.Getenv("HERMES_KANBAN_DB"), ClaimLock: os.Getenv("HERMES_KANBAN_CLAIM_LOCK")}
	if err != nil || id != os.Getenv("HERMES_KANBAN_TASK") || claim.DB == "" || claim.CheckPath() != nil {
		return reject("invalid_kanban_claim")
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "HERMES_KANBAN_") && key != "HERMES_KANBAN_HOME" && key != "HERMES_KANBAN_BUSY_TIMEOUT_MS" || key == "HERMES_SESSION_SOURCE" || key == "HERMES_TENANT" || key == "TERMINAL_CWD" {
			_ = os.Unsetenv(key)
		}
	}
	err = awaitKanbanOwner(claim, diagnostics, func() (*sessionGateway, error) { return connectSessionGateway(8 << 20) }, time.Second, 180*time.Second)
	if err != nil {
		return reject(err.Error())
	}
	db, err := claim.Open()
	if err != nil {
		return reject("invalid_kanban_claim")
	}
	defer db.Close()
	result, err := claim.Result(db)
	if err != nil {
		return 1
	}
	if result.Output != "" {
		fmt.Fprintln(out, result.Output)
	}
	return result.Exit
}

func awaitKanbanOwner(claim kanban.WorkerClaim, diagnostics io.Writer, connect func() (*sessionGateway, error), poll, silence time.Duration) error {
	request := map[string]any{"board": claim.Board, "task_id": claim.TaskID, "run_id": claim.RunID, "claim_lock": claim.ClaimLock, "db": claim.DB}
	sid, admission := "", ""
	last := time.Now()
	delay := poll
	for {
		g, err := connect()
		if err == nil {
			for {
				var receipt map[string]any
				if admission == "" {
					var accepted map[string]any
					accepted, err = g.callTimeout("kanban.run", request, 90*time.Second)
					if err == nil {
						receipt, _ = accepted["receipt"].(map[string]any)
						sid = gatewayText(accepted["session_id"])
						admission = gatewayText(receipt["admission_id"])
						if admission == "" || sid == "" {
							g.socket.CloseNow()
							return errors.New("invalid owner admission")
						}
						fmt.Fprintln(diagnostics, "Session:", sid)
					}
				} else {
					receipt, err = g.call("prompt.receipt", map[string]any{"admission_id": admission, "session_id": sid})
				}
				if err != nil {
					break
				}
				last = time.Now()
				delay = poll
				switch gatewayText(receipt["status"]) {
				case "terminal":
					g.socket.CloseNow()
					return nil
				case "unknown":
					g.socket.CloseNow()
					return errors.New("Kanban execution unknown; retained by owner")
				case "queued", "started":
					time.Sleep(poll)
				default:
					g.socket.CloseNow()
					return errors.New("invalid owner receipt")
				}
			}
			g.socket.CloseNow()
		}
		var refusal *sessionRefusal
		if errors.As(err, &refusal) && refusal.reason != "gateway_draining" {
			return refusal
		}
		if time.Since(last) >= silence {
			return fmt.Errorf("Kanban owner silent for %.0fs", time.Since(last).Seconds())
		}
		time.Sleep(time.Duration(rand.Int64N(max(1, int64(delay)))))
		delay = min(8*time.Second, delay*2)
	}
}
