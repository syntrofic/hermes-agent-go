package kanban

import (
	"fmt"
	"strings"
)

// ShowBoard returns the board metadata for boards show: slug empty → current.
// Read-only; never creates DB/pointer/metadata.
func ShowBoard(slug string) Board {
	if strings.TrimSpace(slug) == "" {
		slug = CurrentBoard()
	} else {
		s, err := normalizeSlug(slug)
		if err != nil || s == "" {
			slug = CurrentBoard()
		} else {
			slug = s
		}
	}
	b := readMetadata(slug)
	b.Counts = taskCounts(slug)
	b.Total = sumCounts(b.Counts)
	b.IsCurrent = slug == CurrentBoard()
	return b
}

// FormatShow is official non-TTY `hermes kanban boards show` typography
// (always the active/current board resolution).
func FormatShow(b Board) string {
	var buf strings.Builder
	fmt.Fprintf(&buf, "Current board: %s\n", b.Slug)
	fmt.Fprintf(&buf, "  Display name: %s\n", b.Name)
	if strings.TrimSpace(b.Description) != "" {
		fmt.Fprintf(&buf, "  Description:  %s\n", b.Description)
	}
	fmt.Fprintf(&buf, "  DB path:      %s\n", b.DBPath)
	tasks := fmt.Sprintf("  Tasks:        %d total", b.Total)
	if len(b.Counts) > 0 {
		tasks += " (" + fmtCounts(b.Counts, "") + ")"
	}
	buf.WriteString(tasks)
	buf.WriteByte('\n')
	return buf.String()
}
