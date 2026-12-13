package slash

import (
	"fmt"
	"os"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
	"github.com/syntrofic/hermes-agent-go/internal/locales"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func rollbackText(home, name string, args ...any) string {
	catalog := locales.New(home)
	text := catalog.Text("", name)
	for i := 0; i+1 < len(args); i += 2 {
		text = strings.ReplaceAll(text, "{"+fmt.Sprint(args[i])+"}", fmt.Sprint(args[i+1]))
	}
	return text
}

func checkpointListText(home, directory string, rows []checkpoints.Snapshot) string {
	if len(rows) == 0 {
		return rollbackText(home, "cli.commands.rollback.none_found", "cwd", directory)
	}
	label := directory
	if directory == "all directories" {
		label = rollbackText(home, "cli.commands.rollback.all_directories")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "📸 Checkpoints for %s:\n\n", label)
	for i, row := range rows {
		stamp := row.Timestamp
		if len(stamp) >= 16 {
			stamp = stamp[:10] + " " + stamp[11:16]
		}
		fmt.Fprintf(&b, "  %d. %s  %s", i+1, row.Short, stamp)
		if row.Workdir != "" && directory == "all directories" {
			fmt.Fprintf(&b, "  [%s]", filepathBase(row.Workdir))
		}
		fmt.Fprintf(&b, "  %s", row.Reason)
		if row.Files > 0 {
			plural := "s"
			if row.Files == 1 {
				plural = ""
			}
			fmt.Fprintf(&b, "  (%d file%s, +%d/-%d)", row.Files, plural, row.Added, row.Removed)
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n  /rollback <N>             restore to checkpoint N\n")
	b.WriteString("  /rollback diff <N>        preview changes since checkpoint N\n")
	b.WriteString("  /rollback <N> <file>      restore a single file from checkpoint N\n")
	return b.String()
}

func filepathBase(path string) string {
	path = strings.TrimRight(path, "/\\")
	if i := strings.LastIndexAny(path, "/\\"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func cmdRollback(args, _ string, env *Env) Result {
	cwd := env.WorkingDir
	if env.CheckpointManager == nil || !env.CheckpointManager.Enabled {
		return textResult(rollbackText(env.hermesHome(), "cli.commands.rollback.not_enabled"))
	}
	words, err := proc.ShlexSplit(args)
	if err != nil {
		return textResult("  " + err.Error())
	}
	all := false
	filtered := words[:0]
	for _, word := range words {
		if strings.EqualFold(word, "--all") || strings.EqualFold(word, "--force") {
			all = true
		} else {
			filtered = append(filtered, word)
		}
	}
	words = filtered
	if len(words) == 0 {
		rows := env.CheckpointManager.List()
		if len(rows) == 0 {
			rows = env.CheckpointManager.ListAll()
			if len(rows) > 0 {
				return textResult(rollbackText(env.hermesHome(), "cli.commands.rollback.none_here_showing_all", "cwd", env.WorkingDir) + "\n" + checkpointListText(env.hermesHome(), "all directories", rows))
			}
		}
		return textResult(checkpointListText(env.hermesHome(), env.WorkingDir, rows))
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	isDiff := strings.EqualFold(words[0], "diff")
	if isDiff && len(words) < 2 {
		return textResult(rollbackText(env.hermesHome(), "cli.commands.rollback.usage_diff"))
	}
	if len(words) > 2 || isDiff && len(words) != 2 {
		return textResult(rollbackText(env.hermesHome(), "cli.commands.rollback.usage_diff"))
	}
	target := words[0]
	file := ""
	if isDiff {
		target = words[1]
	} else if len(words) == 2 {
		file = words[1]
	}
	if isDiff {
		d, err := env.CheckpointManager.Diff(target)
		if err != nil {
			return textResult("  ❌ " + err.Error())
		}
		if d.Stat == "" && d.Text == "" {
			return textResult(rollbackText(env.hermesHome(), "cli.commands.rollback.no_changes_since"))
		}
		var b strings.Builder
		b.WriteString(d.Stat)
		if d.Text != "" {
			lines := strings.Split(d.Text, "\n")
			b.WriteString("\n")
			b.WriteString(strings.Join(lines[:min(80, len(lines))], "\n"))
			if len(lines) > 80 {
				fmt.Fprintf(&b, "\n  %s", rollbackText(env.hermesHome(), "cli.commands.rollback.more_lines", "count", len(lines)-80))
			}
		}
		return Result{Output: b.String() + "\n"}
	}
	result := env.CheckpointManager.Restore(target, file, file == "" && !all)
	if !result.Success {
		return textResult("  ❌ " + result.Error)
	}
	var b strings.Builder
	if file != "" {
		fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "cli.commands.rollback.restored_file", "file", file, "hash", result.RestoredTo, "reason", result.Reason))
	} else {
		fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "cli.commands.rollback.restored_all", "hash", result.RestoredTo, "reason", result.Reason))
	}
	if len(result.SkippedUserEdits) > 0 {
		fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "gateway.rollback.kept_user_edits", "files", strings.Join(result.SkippedUserEdits, ", ")))
	}
	if len(result.SkippedOversize) > 0 {
		fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "gateway.rollback.kept_oversize", "files", strings.Join(result.SkippedOversize, ", ")))
	}
	if len(result.FailedDeletes) > 0 {
		fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "gateway.rollback.failed_deletes", "files", strings.Join(result.FailedDeletes, ", ")))
	}
	fmt.Fprintf(&b, "  %s\n", rollbackText(env.hermesHome(), "cli.commands.rollback.snapshot_saved"))
	return Result{Output: b.String()}
}
