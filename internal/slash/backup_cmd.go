package slash

import (
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/backup"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// cmdBackup is official /backup: snapshot list is read-only; create/restore/prune
// and export/import stay explicit not-implemented (no writes).
func cmdBackup(args string, raw string, env *Env) Result {
	_ = raw
	parts := strings.Fields(args)
	if len(parts) == 0 {
		return textResult(backup.FormatBackupUsage())
	}
	sub := strings.ToLower(parts[0])
	rest := strings.Join(parts[1:], " ")
	switch sub {
	case "snapshot":
		return cmdBackupSnapshot(rest, env)
	case "export", "import":
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "backup "+sub))
	default:
		return textResult(backup.FormatBackupUsage())
	}
}

func cmdBackupSnapshot(args string, env *Env) Result {
	parts := strings.Fields(args)
	sub := "list"
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}
	switch sub {
	case "list", "ls":
		return snapshotList(env)
	case "create", "restore", "rewind", "prune":
		name := sub
		if sub == "rewind" {
			name = "restore"
		}
		return textResult(strings.ReplaceAll(unimplementedFmt, "{name}", "backup snapshot "+name))
	default:
		return textResult(backup.FormatSnapshotUsage(sub))
	}
}

func snapshotList(env *Env) Result {
	homeDir := home.Dir()
	snaps := backup.ListQuickSnapshots(homeDir, 20)
	display := ""
	if env != nil {
		display = env.HomeDisplay
	}
	if display == "" {
		display = home.Display()
	}
	return textResult(backup.FormatSnapshotList(snaps, display))
}
