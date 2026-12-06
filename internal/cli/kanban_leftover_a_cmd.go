package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/argparse"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban", cmdKanbanBare)
	Register("kanban assignees", cmdKanbanAssignees)
	Register("kanban set-model", cmdKanbanSetModel)
	Register("kanban daemon", cmdKanbanDaemon)
	Register("kanban notify-list", cmdKanbanNotifyList)
	Register("kanban notify-subscribe", cmdKanbanNotifySubscribe)
	Register("kanban notify-unsubscribe", cmdKanbanNotifyUnsubscribe)
}

func cmdKanbanBare(c *Ctx) int {
	root, err := Root()
	if err != nil {
		fmt.Fprintf(c.Stderr, "usage: hermes kanban <action> [options]\nRun 'hermes kanban --help' for the full list of actions.\n")
		return 0
	}
	var sub *argparse.Action
	for _, a := range root.Actions {
		if a.Kind == "_SubParsersAction" {
			sub = a
			break
		}
	}
	if sub == nil {
		fmt.Fprintf(c.Stderr, "usage: hermes kanban <action> [options]\nRun 'hermes kanban --help' for the full list of actions.\n")
		return 0
	}
	p := sub.Subparser("kanban")
	if p == nil {
		fmt.Fprintf(c.Stderr, "usage: hermes kanban <action> [options]\nRun 'hermes kanban --help' for the full list of actions.\n")
		return 0
	}
	fmt.Fprint(c.Stdout, p.FormatHelp())
	return 0
}

func cmdKanbanAssignees(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	data, err := kanban.KnownAssignees(db)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		printPyJSON(c.Stdout, data)
		return 0
	}
	if len(data) == 0 {
		fmt.Fprintln(c.Stdout, "(no assignees — create a profile with `hermes -p <name> setup`)")
		return 0
	}
	fmt.Fprintf(c.Stdout, "%-20s  %-8s  COUNTS\n", "NAME", "ON DISK")
	for _, entry := range data {
		onDisk := "no"
		if entry.OnDisk {
			onDisk = "yes"
		}
		fmt.Fprintf(c.Stdout, "%-20s  %-8s  %s\n", entry.Name, onDisk, kanban.FmtCounts(entry.Counts, "(idle)"))
	}
	return 0
}

func cmdKanbanSetModel(c *Ctx) int {
	model := optStr(c, "model")
	if model != nil {
		low := strings.ToLower(*model)
		if low == "none" || low == "-" || low == "null" || *model == "" {
			model = nil
		}
	}
	provider := optStr(c, "provider")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	ok, err := kanban.SetModelOverride(db, strArg(c, "task_id"), model, provider)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 2
	}
	if !ok {
		fmt.Fprintf(c.Stderr, "no such task: %s\n", strArg(c, "task_id"))
		return 1
	}
	if model != nil && *model != "" {
		label := *model
		if provider != nil && *provider != "" {
			label = *provider + ":" + *model
		}
		fmt.Fprintf(c.Stdout, "Set model override on %s: %s (applies on next dispatch)\n", strArg(c, "task_id"), label)
	} else {
		fmt.Fprintf(c.Stdout, "Cleared model override on %s (worker uses its profile default)\n", strArg(c, "task_id"))
	}
	return 0
}

const kanbanDaemonDeprecated = `hermes kanban daemon: DEPRECATED — the dispatcher now runs
inside the gateway. To use kanban:

    hermes gateway start       # starts the gateway + embedded dispatcher

Ready tasks will be picked up on the next dispatcher tick
(default: every 60 seconds). Configure via config.yaml:

    kanban:
      dispatch_in_gateway: true      # default
      dispatch_interval_seconds: 60
      failure_limit: 2              # consecutive non-success attempts before auto-block

Running both the gateway AND this standalone daemon will
race for claims. If you truly need the old standalone
daemon (no gateway available), rerun with --force.`

func cmdKanbanDaemon(c *Ctx) int {
	if !boolArg(c, "force") {
		fmt.Fprintln(c.Stderr, kanbanDaemonDeprecated)
		return 2
	}
	// Init before "started" so DB path errors surface immediately (official).
	if _, _, err := kanban.OpenRW(""); err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	pidfile := strArg(c, "pidfile")
	if pidfile != "" {
		if err := kanban.WritePidfile(pidfile); err != nil {
			fmt.Fprintf(c.Stderr, "warning: could not write pidfile %s: %v\n", pidfile, err)
		} else {
			defer func() { _ = os.Remove(pidfile) }()
		}
	}
	interval := floatArg(c, "interval", 60.0)
	var maxSpawn *int
	if v, ok := c.Args["max"]; ok && v != nil {
		switch x := v.(type) {
		case int:
			maxSpawn = &x
		case int64:
			i := int(x)
			maxSpawn = &i
		case float64:
			i := int(x)
			maxSpawn = &i
		}
	}
	fmt.Fprintf(c.Stderr,
		"Kanban dispatcher running STANDALONE via --force (interval=%vs, pid=%d). Ctrl-C to stop. NOTE: if a gateway is also running with dispatch_in_gateway=true (default), you have two dispatchers racing for claims.\n",
		formatDaemonInterval(interval), os.Getpid())
	return kanban.RunDaemon(kanban.DaemonOpts{
		Interval:     interval,
		MaxSpawn:     maxSpawn,
		FailureLimit: intArg(c, "failure_limit", kanban.DefaultFailureLimit),
		Verbose:      boolArg(c, "verbose"),
		Out:          c.Stdout,
		Err:          c.Stderr,
	})
}

func formatDaemonInterval(v float64) string {
	// Python f"{interval}" for 5.0 → "5.0"
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func cmdKanbanNotifyList(c *Ctx) int {
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	var tid *string
	if s := strArg(c, "task_id"); s != "" {
		tid = &s
	}
	subs, err := kanban.ListNotifySubs(db, tid)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		printPyJSON(c.Stdout, subs)
		return 0
	}
	if len(subs) == 0 {
		fmt.Fprintln(c.Stdout, "(no subscriptions)")
		return 0
	}
	for _, s := range subs {
		thr := ""
		if s.ThreadID != "" {
			thr = ":" + s.ThreadID
		}
		dmode := "notify"
		if s.DeliveryMode != "" {
			dmode = s.DeliveryMode
		}
		ctype := "dm"
		if s.ChatType != nil && *s.ChatType != "" {
			ctype = *s.ChatType
		}
		extras := ""
		if s.NotifierProfile != nil && *s.NotifierProfile != "" {
			extras += "  owner=" + *s.NotifierProfile
		}
		if ctype != "dm" {
			extras += "  chat_type=" + ctype
		}
		if s.UserIDAlt != nil && *s.UserIDAlt != "" {
			extras += "  user_id_alt=" + *s.UserIDAlt
		}
		if dmode != "notify" {
			extras += "  mode=" + dmode
		}
		fmt.Fprintf(c.Stdout, "  %-10s  %s:%s%s  (since event %d)%s\n",
			s.TaskID, s.Platform, s.ChatID, thr, s.LastEventID, extras)
	}
	return 0
}

func cmdKanbanNotifySubscribe(c *Ctx) int {
	taskID := strArg(c, "task_id")
	platform := strArg(c, "platform")
	chatID := strArg(c, "chat_id")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	var one int
	if err := db.QueryRow(`SELECT 1 FROM tasks WHERE id = ?`, taskID).Scan(&one); err != nil {
		fmt.Fprintf(c.Stderr, "no such task: %s\n", taskID)
		return 1
	}
	threadArg := optStr(c, "thread_id")
	chatType := optStr(c, "chat_type")
	threadID, note := kanban.ResolveSubscribeThread(db, taskID, platform, chatID, threadArg, chatType)
	if note != "" {
		fmt.Fprintln(c.Stderr, note)
	}
	meta := map[string]any{}
	if v := strArg(c, "parent_chat_id"); v != "" {
		meta["parent_chat_id"] = v
	}
	if v := strArg(c, "guild_id"); v != "" {
		meta["guild_id"] = v
	}
	var notifier *string
	if s := strArg(c, "notifier_profile"); s != "" {
		notifier = &s
	} else {
		a := kanban.ProfileAuthor()
		notifier = &a
	}
	err = kanban.AddNotifySub(db, taskID, platform, chatID, threadID,
		optStr(c, "user_id"), optStr(c, "user_id_alt"), chatType, notifier,
		optStr(c, "delivery_mode"), meta)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	thr := ""
	if threadID != nil && *threadID != "" {
		thr = ":" + *threadID
	}
	fmt.Fprintf(c.Stdout, "Subscribed %s:%s%s to %s\n", platform, chatID, thr, taskID)
	return 0
}

func cmdKanbanNotifyUnsubscribe(c *Ctx) int {
	taskID := strArg(c, "task_id")
	platform := strArg(c, "platform")
	chatID := strArg(c, "chat_id")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	threadID := kanban.ResolveUnsubscribeThread(db, taskID, platform, chatID, optStr(c, "thread_id"))
	ok, err := kanban.RemoveNotifySub(db, taskID, platform, chatID, threadID)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if !ok {
		fmt.Fprintln(c.Stderr, "(no such subscription)")
		return 1
	}
	fmt.Fprintf(c.Stdout, "Unsubscribed from %s\n", taskID)
	return 0
}
