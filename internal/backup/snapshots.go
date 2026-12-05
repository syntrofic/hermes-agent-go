package backup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// QuickSnapshotsDir is official _QUICK_SNAPSHOTS_DIR under $HERMES_HOME.
const QuickSnapshotsDir = "state-snapshots"

// Snapshot is one list_quick_snapshots row (manifest subset).
type Snapshot struct {
	ID        string
	FileCount int
	TotalSize int64
	Label     string
}

// QuickRoot is home/state-snapshots.
func QuickRoot(home string) string {
	return filepath.Join(home, QuickSnapshotsDir)
}

// ListQuickSnapshots is official list_quick_snapshots: read-only scan of
// fixture home/state-snapshots, newest name first. Symlink roots/entries are
// refused (no escape). Missing root → empty. Never creates/prunes/restores.
// Dirs without a regular manifest.json are skipped (official).
func ListQuickSnapshots(home string, limit int) []Snapshot {
	if strings.TrimSpace(home) == "" {
		return nil
	}
	if limit <= 0 {
		limit = 20
	}
	root := filepath.Clean(QuickRoot(home))
	st, err := os.Lstat(root)
	if err != nil || st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil
	}
	ents, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, de := range ents {
		name := de.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".partial") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		names = append(names, name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	var out []Snapshot
	for _, name := range names {
		dir := filepath.Join(root, name)
		if !underDir(root, dir) {
			continue
		}
		s, ok := readManifest(dir, name)
		if !ok {
			continue
		}
		out = append(out, s)
		if len(out) >= limit {
			break
		}
	}
	return out
}

// readManifest returns ok=false when manifest is missing (official skips).
// Corrupt JSON → id=dir name, zeros (official).
func readManifest(dir, id string) (Snapshot, bool) {
	path := filepath.Join(dir, "manifest.json")
	st, err := os.Lstat(path)
	if err != nil {
		return Snapshot{}, false
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.Mode().IsRegular() {
		return Snapshot{}, false
	}
	if !underDir(dir, path) {
		return Snapshot{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{ID: id}, true
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return Snapshot{ID: id}, true
	}
	s := Snapshot{ID: id}
	if v, ok := raw["id"].(string); ok && strings.TrimSpace(v) != "" {
		s.ID = v
	}
	s.FileCount = asInt(raw["file_count"])
	s.TotalSize = asInt64(raw["total_size"])
	if v, ok := raw["label"].(string); ok {
		s.Label = v
	}
	return s, true
}

func asInt(v any) int {
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case int64:
		return int(x)
	default:
		return 0
	}
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int:
		return int64(x)
	case int64:
		return x
	default:
		return 0
	}
}

func underDir(root, path string) bool {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// FormatSize is official _snapshot_list size typography.
func FormatSize(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1024*1024 {
		return fmt.Sprintf("%.0f KB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
}

// FormatSnapshotList is official _snapshot_list typography (English catalog).
// homeDisplay is display_hermes_home(); empty → "$HERMES_HOME".
func FormatSnapshotList(snaps []Snapshot, homeDisplay string) string {
	if len(snaps) == 0 {
		return "  No state snapshots yet.\n  Create one: /backup snapshot create [label]\n"
	}
	dir := homeDisplay
	if dir == "" {
		dir = "$HERMES_HOME"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  State snapshots (%s/state-snapshots/):\n\n", dir)
	fmt.Fprintf(&b, "  %3s  %-35s %5s %10s %s\n", "#", "ID", "Files", "Size", "Label")
	fmt.Fprintf(&b, "  %s  %s %s %s %s\n",
		strings.Repeat("─", 3), strings.Repeat("─", 35), strings.Repeat("─", 5),
		strings.Repeat("─", 10), strings.Repeat("─", 20))
	for i, s := range snaps {
		fmt.Fprintf(&b, "  %3d  %-35s %5d %10s %s\n",
			i+1, s.ID, s.FileCount, FormatSize(s.TotalSize), s.Label)
	}
	return b.String()
}

// FormatBackupUsage is official commands.backup_usage with two-space prefix.
func FormatBackupUsage() string {
	lines := []string{
		"Usage: /backup <subcommand>",
		"/backup snapshot [list|create [label]|restore <id>|prune [N]] — state snapshots of Hermes config/state",
		"/backup export [profile] [-o output.tar.gz] — export a profile to a shareable archive",
		"/backup import <archive.tar.gz> [--name <name>] — import a shared profile archive as a new profile",
	}
	var b strings.Builder
	for _, line := range lines {
		b.WriteString("  ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// FormatSnapshotUsage is official snapshot.usage / unknown_subcommand pair.
func FormatSnapshotUsage(subcommand string) string {
	var b strings.Builder
	if subcommand != "" {
		fmt.Fprintf(&b, "  Unknown subcommand: %s\n", subcommand)
	}
	b.WriteString("  Usage: /backup snapshot [list|create [label]|restore <id>|prune [N]]\n")
	return b.String()
}
