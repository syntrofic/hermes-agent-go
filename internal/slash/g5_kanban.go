package slash

import (
	"fmt"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

// Official bare /kanban / help text (kanban.run_slash).
const kanbanBareHelp = `**/kanban** — manage the shared task board.

Common subcommands:
  ` + "`list` (alias `ls`)" + `   List tasks on the current board
  ` + "`show <id>`" + `           Task details + comments + events
  ` + "`stats`" + `               Per-status / per-assignee counts
  ` + "`create <title>…`" + `     Create a task (auto-subscribes you to events)
  ` + "`comment <id> <msg>`" + `  Append a comment
  ` + "`attach <id> <path>`" + `  Attach a local file; ` + "`attachments <id>`" + ` to list
  ` + "`complete <id>…`" + `      Mark task(s) done
  ` + "`request-review <id>`" + ` Enter first-class review; ` + "`request-changes <id> <reason>`" + ` returns an active review to its implementer
  ` + "`block <id> [reason]`" + ` Mark blocked; ` + "`schedule <id> [reason]`" + ` parks time-delay work; ` + "`unblock <id>`" + ` to revive
  ` + "`assign <id> <profile>`" + `  Reassign
  ` + "`boards list`" + `         Show all boards
  ` + "`assignees`" + `           Known profiles + counts
  ` + "`context <id>`" + `        Full worker-context dump
  ` + "`runs <id>`" + `           Attempt history
  ` + "`log <id>`" + `            Worker log

Run ` + "`/kanban <subcommand> -h`" + ` for arguments. Read-only commands are safe while an agent is running.`

// Official argparse invalid-choice dump for an unknown top-level verb (recorded v0.23.6).
const kanbanUnknownVerb = `⚠ /kanban usage error
usage: /kanban [-h] [--board <slug>]
               {init,boards,create,swarm,list,ls,show,assign,set-model,reclaim,reassign,diagnostics,diag,link,unlink,claim,comment,attach,attachments,attach-rm,complete,edit,block,schedule,unblock,request-review,request-changes,reopen-review,promote,archive,tail,dispatch,daemon,watch,stats,notify-subscribe,notify-list,notify-unsubscribe,log,runs,heartbeat,assignees,context,specify,decompose,gc,repair} ...
argument kanban_action: invalid choice: '%s' (choose from 'init', 'boards', 'create', 'swarm', 'list', 'ls', 'show', 'assign', 'set-model', 'reclaim', 'reassign', 'diagnostics', 'diag', 'link', 'unlink', 'claim', 'comment', 'attach', 'attachments', 'attach-rm', 'complete', 'edit', 'block', 'schedule', 'unblock', 'request-review', 'request-changes', 'reopen-review', 'promote', 'archive', 'tail', 'dispatch', 'daemon', 'watch', 'stats', 'notify-subscribe', 'notify-list', 'notify-unsubscribe', 'log', 'runs', 'heartbeat', 'assignees', 'context', 'specify', 'decompose', 'gc', 'repair')`

func cmdKanban(args, raw string, _ *Env) Result {
	rest := strings.TrimSpace(args)
	if rest == "" || rest == "help" || rest == "--help" || rest == "-h" || rest == "?" {
		return textResult(kanbanBareHelp + "\n")
	}
	tokens := strings.Fields(rest)
	if len(tokens) == 0 {
		return textResult(kanbanBareHelp + "\n")
	}
	switch tokens[0] {
	case "boards":
		return kanbanBoardsSlash(tokens[1:])
	case "list", "ls":
		tasks, err := kanban.ListTasks(kanban.ListTaskOpts{})
		if err != nil {
			return textResult(fmt.Sprintf("(._.) kanban error: %v\n", err))
		}
		return textResult(kanban.FormatTaskList(tasks, kanban.ListTaskOpts{}))
	case "show":
		if len(tokens) < 2 {
			return textResult("⚠ /kanban usage error\n" + "usage: /kanban show [-h] [--json] [--state-type {status,custom}] [--state-name STATE_NAME] task_id\n")
		}
		s, ok := kanban.GetTaskShow(tokens[1], kanban.ShowTaskOpts{})
		if !ok {
			return textResult(kanban.FormatTaskShowNotFound(tokens[1]))
		}
		return textResult(kanban.FormatTaskShow(*s))
	case "diagnostics", "diag":
		// Available on main; keep a minimal route — full flag parity later.
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "kanban "+tokens[0]) + "\n")
	default:
		// Prefer exact official invalid-choice typography when the verb is unknown.
		return textResult(fmt.Sprintf(kanbanUnknownVerb+"\n", tokens[0]))
	}
}

func kanbanBoardsSlash(tokens []string) Result {
	if len(tokens) == 0 {
		tokens = []string{"list"}
	}
	switch tokens[0] {
	case "list", "ls":
		boards := kanban.ListBoards(kanban.ListOpts{})
		return textResult(kanban.FormatList(boards, kanban.ListOpts{}))
	case "show", "current":
		return textResult(kanban.FormatShow(kanban.ShowBoard("")))
	case "create", "new":
		if len(tokens) < 2 {
			return textResult("⚠ /kanban usage error\nusage: /kanban boards create [-h] [--name NAME] [--description DESCRIPTION] [--icon ICON] [--color COLOR] [--default-workdir DEFAULT_WORKDIR] [--switch] slug\n")
		}
		slug := tokens[1]
		already := kanban.BoardExists(slug) && slug != kanban.DefaultBoard
		meta, err := kanban.CreateBoard(slug, kanban.MetaPatch{})
		if err != nil {
			return textResult(fmt.Sprintf("(._.) kanban error: %v\n", err))
		}
		return textResult(kanban.FormatCreate(meta, already, false))
	case "switch", "use":
		if len(tokens) < 2 {
			return textResult("⚠ /kanban usage error\nusage: /kanban boards switch [-h] slug\n")
		}
		slug := tokens[1]
		if !kanban.BoardExists(slug) {
			return textResult(fmt.Sprintf("kanban boards switch: board %s does not exist. Create it with `hermes kanban boards create %s`.\n",
				kanban.PyRepr(slug), slug))
		}
		if kanban.ReadMetadata(slug).Archived {
			return textResult(fmt.Sprintf("kanban boards switch: board %s is archived.\n", kanban.PyRepr(slug)))
		}
		if _, err := kanban.SetCurrentBoard(slug); err != nil {
			return textResult(fmt.Sprintf("(._.) kanban error: %v\n", err))
		}
		return textResult(kanban.FormatSwitch(slug))
	case "rm", "remove":
		if len(tokens) < 2 {
			return textResult("⚠ /kanban usage error\nusage: /kanban boards rm [-h] [--delete] slug\n")
		}
		res, err := kanban.RemoveBoard(tokens[1], true) // archive
		if err != nil {
			return textResult(fmt.Sprintf("(._.) kanban error: %v\n", err))
		}
		return textResult(kanban.FormatRemove(res))
	case "delete":
		if len(tokens) < 2 {
			return textResult("⚠ /kanban usage error\nusage: /kanban boards delete [-h] slug\n")
		}
		res, err := kanban.RemoveBoard(tokens[1], false)
		if err != nil {
			return textResult(fmt.Sprintf("(._.) kanban error: %v\n", err))
		}
		return textResult(kanban.FormatRemove(res))
	default:
		return textResult(`⚠ /kanban usage error
usage: /kanban boards [-h]
                      {list,ls,create,new,rm,remove,delete,switch,use,show,current,rename,set-default-workdir,export,import} ...
` + fmt.Sprintf("argument boards_action: invalid choice: '%s'\n", tokens[0]))
	}
}
