package kanban

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "modernc.org/sqlite"
)

// Board is one list_boards row (metadata + list enrichments).
type Board struct {
	Slug           string         `json:"slug"`
	Name           string         `json:"name"`
	Description    string         `json:"description"`
	Icon           string         `json:"icon"`
	Color          string         `json:"color"`
	DefaultWorkdir any            `json:"default_workdir"`
	ProjectID      any            `json:"project_id"`
	CreatedAt      any            `json:"created_at"`
	Archived       bool           `json:"archived"`
	DBPath         string         `json:"db_path"`
	IsCurrent      bool           `json:"is_current"`
	Counts         map[string]int `json:"counts"`
	Total          int            `json:"total"`
}

// ListOpts are hermes kanban boards list flags.
type ListOpts struct {
	JSON bool
	All  bool // include archived
}

// ListBoards is official list_boards + list enrichments (is_current/counts/total).
// Read-only: never creates board dirs, current pointer, or databases.
func ListBoards(opts ListOpts) []Board {
	entries := []Board{readMetadata(DefaultBoard)}
	seen := map[string]bool{DefaultBoard: true}
	root := BoardsRoot()
	if st, err := os.Lstat(root); err == nil && st.IsDir() {
		ents, err := os.ReadDir(root)
		if err == nil {
			sort.Slice(ents, func(i, j int) bool {
				return strings.ToLower(ents[i].Name()) < strings.ToLower(ents[j].Name())
			})
			for _, de := range ents {
				name := de.Name()
				if name == "_archived" {
					continue
				}
				child := filepath.Join(root, name)
				info, err := os.Lstat(child)
				if err != nil {
					continue
				}
				if info.Mode()&os.ModeSymlink != 0 {
					target, err := filepath.EvalSymlinks(child)
					if err != nil || !underDir(Home(), target) {
						continue
					}
					tst, err := os.Stat(target)
					if err != nil || !tst.IsDir() {
						continue
					}
				} else if !info.IsDir() {
					continue
				}
				normed, err := normalizeSlug(name)
				if err != nil || normed == "" || seen[normed] {
					continue
				}
				if !dirHoldsBoard(child) {
					continue
				}
				meta := readMetadata(normed)
				if meta.Archived && !opts.All {
					continue
				}
				entries = append(entries, meta)
				seen[normed] = true
			}
		}
	}
	current := CurrentBoard()
	for i := range entries {
		entries[i].IsCurrent = entries[i].Slug == current
		entries[i].Counts = taskCounts(entries[i].Slug)
		entries[i].Total = sumCounts(entries[i].Counts)
	}
	return entries
}

// CurrentBoard is official get_current_board (env + current file + default).
func CurrentBoard() string {
	for _, candidate := range []string{
		strings.TrimSpace(os.Getenv("HERMES_KANBAN_BOARD")),
	} {
		if found := existingBoard(candidate); found != "" {
			return found
		}
	}
	f := CurrentBoardPath()
	if data, err := os.ReadFile(f); err == nil {
		val := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
		if found := existingBoard(val); found != "" {
			return found
		}
	}
	return DefaultBoard
}

func existingBoard(candidate string) string {
	if candidate == "" {
		return ""
	}
	normed, err := normalizeSlug(candidate)
	if err != nil || normed == "" {
		return ""
	}
	if !boardExists(normed) {
		return ""
	}
	if readMetadata(normed).Archived {
		return ""
	}
	return normed
}

func boardExists(slug string) bool {
	if slug == DefaultBoard {
		return true
	}
	return dirHoldsBoard(BoardDir(slug))
}

func dirHoldsBoard(d string) bool {
	st, err := os.Lstat(filepath.Join(d, "board.json"))
	return err == nil && (st.Mode().IsRegular() || st.Mode()&os.ModeSymlink != 0)
}

func defaultDisplayName(slug string) string {
	parts := strings.FieldsFunc(strings.ReplaceAll(slug, "_", "-"), func(r rune) bool { return r == '-' })
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(p[:1]) + p[1:]
	}
	out := strings.Join(parts, " ")
	if out == "" {
		return slug
	}
	return out
}

func readMetadata(slug string) Board {
	s := slugOrDefault(slug)
	b := Board{
		Slug:           s,
		Name:           defaultDisplayName(s),
		Description:    "",
		Icon:           "",
		Color:          "",
		DefaultWorkdir: nil,
		ProjectID:      nil,
		CreatedAt:      nil,
		Archived:       false,
		DBPath:         DBPath(s),
		Counts:         map[string]int{},
	}
	p := MetadataPath(s)
	data, err := os.ReadFile(p)
	if err != nil {
		return b
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return b
	}
	raw["slug"] = s // trust directory
	if v, ok := raw["name"].(string); ok && strings.TrimSpace(v) != "" {
		b.Name = v
	}
	if v, ok := raw["description"].(string); ok {
		b.Description = v
	}
	if v, ok := raw["icon"].(string); ok {
		b.Icon = v
	}
	if v, ok := raw["color"].(string); ok {
		b.Color = v
	}
	if v, ok := raw["archived"].(bool); ok {
		b.Archived = v
	}
	if v, exists := raw["default_workdir"]; exists {
		b.DefaultWorkdir = v
	}
	if v, exists := raw["project_id"]; exists {
		b.ProjectID = v
	}
	if v, exists := raw["created_at"]; exists {
		b.CreatedAt = v
	}
	b.DBPath = DBPath(s)
	return b
}

func taskCounts(slug string) map[string]int {
	out := map[string]int{}
	path := DBPath(slug)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return out
	}
	// Read-only open; never create.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return out
	}
	defer db.Close()
	rows, err := db.Query(`SELECT status, COUNT(*) AS n FROM tasks GROUP BY status`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			continue
		}
		out[status] = n
	}
	return out
}

func sumCounts(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

// FormatList is official boards list text/--json typography.
func FormatList(boards []Board, opts ListOpts) string {
	if opts.JSON {
		b, err := json.MarshalIndent(boards, "", "  ")
		if err != nil {
			return "[]\n"
		}
		return string(b) + "\n"
	}
	if len(boards) == 0 {
		return "(no boards — create one with `hermes kanban boards create <slug>`)\n"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-2s  %-24s  %-28s  %s\n", "", "SLUG", "NAME", "COUNTS")
	for _, board := range boards {
		marker := " "
		if board.IsCurrent {
			marker = "●"
		}
		name := board.Name
		if board.Archived {
			name += " [archived]"
		}
		fmt.Fprintf(&b, "%-2s  %-24s  %-28s  %s\n", marker, board.Slug, name, fmtCounts(board.Counts, "(empty)"))
	}
	fmt.Fprintf(&b, "\nCurrent board: %s\n", CurrentBoard())
	if len(boards) > 1 {
		b.WriteString("Switch boards with `hermes kanban boards switch <slug>`.\n")
	}
	return b.String()
}

func fmtCounts(counts map[string]int, empty string) string {
	if len(counts) == 0 {
		return empty
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, counts[k]))
	}
	return strings.Join(parts, ", ")
}
