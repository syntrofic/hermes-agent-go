package kanban

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// nowUnix is official time.time() seconds; tests may stub it.
var nowUnix = func() int64 { return time.Now().Unix() }

// MetaPatch is the official write_board_metadata kwargs.
// A nil pointer means "leave unchanged"; a non-nil empty string clears
// default_workdir / project_id and, for name, falls back to the title-cased slug.
type MetaPatch struct {
	Name           *string
	Description    *string
	Icon           *string
	Color          *string
	Archived       *bool
	DefaultWorkdir *string
	ProjectID      *string
}

// RequireSlug is official _require_slug.
func RequireSlug(slug string) (string, error) {
	normed, err := normalizeSlug(slug)
	if err != nil {
		return "", err
	}
	if normed == "" {
		return "", fmt.Errorf("board slug is required")
	}
	return normed, nil
}

// NormalizeSlug is official _normalize_board_slug (empty → "", invalid → error).
func NormalizeSlug(slug string) (string, error) { return normalizeSlug(slug) }

// BoardExists is official board_exists.
func BoardExists(slug string) bool { return boardExists(slugOrDefault(slug)) }

// ReadMetadata is official read_board_metadata.
func ReadMetadata(slug string) Board { return readMetadata(slug) }

// WriteBoardMetadata is official write_board_metadata.
func WriteBoardMetadata(board string, patch MetaPatch) (Board, error) {
	slug := slugOrDefault(board)
	meta := readMetadata(slug)
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" {
			name = defaultDisplayName(slug)
		}
		meta.Name = name
	}
	if patch.Description != nil {
		meta.Description = *patch.Description
	}
	if patch.Icon != nil {
		meta.Icon = *patch.Icon
	}
	if patch.Color != nil {
		meta.Color = *patch.Color
	}
	if patch.Archived != nil {
		meta.Archived = *patch.Archived
	}
	if patch.DefaultWorkdir != nil {
		if *patch.DefaultWorkdir == "" {
			meta.DefaultWorkdir = nil
		} else {
			meta.DefaultWorkdir = *patch.DefaultWorkdir
		}
	}
	if patch.ProjectID != nil {
		if *patch.ProjectID == "" {
			meta.ProjectID = nil
		} else {
			meta.ProjectID = *patch.ProjectID
		}
	}
	if createdAtEmpty(meta.CreatedAt) {
		meta.CreatedAt = nowUnix()
	}
	path := MetadataPath(slug)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Board{}, err
	}
	if err := writeBoardJSON(path, meta); err != nil {
		return Board{}, err
	}
	meta.DBPath = DBPath(slug)
	return meta, nil
}

func createdAtEmpty(v any) bool {
	if v == nil {
		return true
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) == ""
	case float64:
		return t == 0
	case int:
		return t == 0
	case int64:
		return t == 0
	case json.Number:
		return t == "" || t == "0"
	default:
		return false
	}
}

// boardFile is official board.json field order (db_path is never persisted).
type boardFile struct {
	Slug           string `json:"slug"`
	Name           string `json:"name"`
	Description    string `json:"description"`
	Icon           string `json:"icon"`
	Color          string `json:"color"`
	DefaultWorkdir any    `json:"default_workdir"`
	ProjectID      any    `json:"project_id"`
	CreatedAt      any    `json:"created_at"`
	Archived       bool   `json:"archived"`
}

func writeBoardJSON(path string, b Board) error {
	payload := boardFile{
		Slug: b.Slug, Name: b.Name, Description: b.Description,
		Icon: b.Icon, Color: b.Color, DefaultWorkdir: b.DefaultWorkdir,
		ProjectID: b.ProjectID, CreatedAt: b.CreatedAt, Archived: b.Archived,
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(payload); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// CreateBoard is official create_board (mkdir -p: existing board is updated and returned).
func CreateBoard(slug string, patch MetaPatch) (Board, error) {
	normed, err := RequireSlug(slug)
	if err != nil {
		return Board{}, err
	}
	archived := false
	patch.Archived = &archived
	meta, err := WriteBoardMetadata(normed, patch)
	if err != nil {
		return Board{}, err
	}
	if _, err := InitDB(normed); err != nil {
		return Board{}, err
	}
	meta.DBPath = DBPath(normed)
	return meta, nil
}

// SetCurrentBoard is official set_current_board (does not check the board exists).
func SetCurrentBoard(slug string) (string, error) {
	normed, err := RequireSlug(slug)
	if err != nil {
		return "", err
	}
	path := CurrentBoardPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(normed+"\n"), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// ClearCurrentBoard is official clear_current_board.
func ClearCurrentBoard() error {
	err := os.Remove(CurrentBoardPath())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RemoveResult is official remove_board's return dict.
type RemoveResult struct {
	Slug    string
	Action  string // "archived" or "deleted"
	NewPath string
}

// RemoveBoard is official remove_board. archive=true moves to boards/_archived/.
func RemoveBoard(slug string, archive bool) (RemoveResult, error) {
	normed, err := RequireSlug(slug)
	if err != nil {
		return RemoveResult{}, err
	}
	if normed == DefaultBoard {
		return RemoveResult{}, fmt.Errorf("the 'default' board cannot be removed")
	}
	d := BoardDir(normed)
	st, err := os.Lstat(d)
	if err != nil || !st.IsDir() {
		return RemoveResult{}, fmt.Errorf("board %s does not exist", pyRepr(normed))
	}
	if CurrentBoard() == normed {
		if err := ClearCurrentBoard(); err != nil {
			return RemoveResult{}, err
		}
	}
	if archive {
		prior := readMetadata(normed)
		archiveRoot := filepath.Join(BoardsRoot(), "_archived")
		if err := os.MkdirAll(archiveRoot, 0o755); err != nil {
			return RemoveResult{}, err
		}
		ts := nowUnix()
		target := filepath.Join(archiveRoot, fmt.Sprintf("%s-%d", normed, ts))
		for suffix := 1; lexists(target); suffix++ {
			target = filepath.Join(archiveRoot, fmt.Sprintf("%s-%d-%d", normed, ts, suffix))
		}
		if err := os.Rename(d, target); err != nil {
			return RemoveResult{}, err
		}
		name, desc, icon, color := prior.Name, prior.Description, prior.Icon, prior.Color
		var wd, pid *string
		if prior.DefaultWorkdir != nil {
			s := stringify(prior.DefaultWorkdir)
			wd = &s
		}
		if prior.ProjectID != nil {
			s := stringify(prior.ProjectID)
			pid = &s
		}
		archived := true
		if _, err := WriteBoardMetadata(normed, MetaPatch{
			Name: &name, Description: &desc, Icon: &icon, Color: &color,
			DefaultWorkdir: wd, ProjectID: pid, Archived: &archived,
		}); err != nil {
			return RemoveResult{}, err
		}
		return RemoveResult{Slug: normed, Action: "archived", NewPath: target}, nil
	}
	if err := os.RemoveAll(d); err != nil {
		return RemoveResult{}, err
	}
	return RemoveResult{Slug: normed, Action: "deleted", NewPath: ""}, nil
}

func lexists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func stringify(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

// pyRepr is Python str.__repr__ for typical typography (single quotes).
func pyRepr(s string) string {
	r := strings.ReplaceAll(s, `\`, `\\`)
	r = strings.ReplaceAll(r, `'`, `\'`)
	return "'" + r + "'"
}

// FormatCreate is official _cmd_boards_create typography.
func FormatCreate(meta Board, already, switched bool) string {
	verb := "created"
	if already {
		verb = "already exists"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Board %s %s.\n  Display name: %s\n  DB path:      %s\n",
		pyRepr(meta.Slug), verb, meta.Name, meta.DBPath)
	if switched {
		fmt.Fprintf(&b, "  Switched to %s.\n", pyRepr(meta.Slug))
	} else {
		fmt.Fprintf(&b, "  Use `hermes kanban boards switch %s` to make it current.\n", meta.Slug)
	}
	return b.String()
}

// FormatRemove is official _cmd_boards_rm typography.
func FormatRemove(res RemoveResult) string {
	if res.Action == "archived" {
		return fmt.Sprintf("Board %s archived → %s\n"+
			"Recover by moving the directory back to <root>/kanban/boards/<slug>/ "+
			"and deleting the archived tombstone board.json left in its place.\n",
			pyRepr(res.Slug), res.NewPath)
	}
	return fmt.Sprintf("Board %s deleted.\n", pyRepr(res.Slug))
}

// FormatSwitch is official _cmd_boards_switch success typography.
func FormatSwitch(slug string) string {
	return fmt.Sprintf("Active board is now %s.\n", pyRepr(slug))
}

// FormatRename is official _cmd_boards_rename typography.
func FormatRename(slug, name string) string {
	return fmt.Sprintf("Board %s renamed to %s.\n", pyRepr(slug), pyRepr(name))
}

// FormatSetDefaultWorkdir is official _cmd_boards_set_default_workdir typography.
func FormatSetDefaultWorkdir(slug string, newVal any) string {
	if s := stringify(newVal); s != "" && newVal != nil {
		return fmt.Sprintf("Board %s default workdir set to %s.\n", pyRepr(slug), pyRepr(s))
	}
	return fmt.Sprintf("Board %s default workdir cleared.\n", pyRepr(slug))
}

// PyRepr is Python repr() typography for typography-sensitive CLI messages.
func PyRepr(s string) string { return pyRepr(s) }

// SetNowUnixForTest stubs official time.time() seconds. t may be nil in ad-hoc use;
// when provided, the previous clock is restored at cleanup.
func SetNowUnixForTest(t interface{ Cleanup(func()) }, ts int64) {
	prev := nowUnix
	nowUnix = func() int64 { return ts }
	if t != nil {
		t.Cleanup(func() { nowUnix = prev })
	}
}
