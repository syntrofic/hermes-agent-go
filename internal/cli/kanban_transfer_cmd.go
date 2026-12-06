package cli

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/version"
)

// Official hermes_cli/kanban_transfer.py + kanban_boards._cmd_boards_export/import.

func init() {
	Register("kanban boards export", cmdKanbanBoardsExport)
	Register("kanban boards import", cmdKanbanBoardsImport)
}

type kanbanExportResult struct {
	Board   string               `json:"board"`
	Archive string               `json:"archive"`
	Size    int64                `json:"size"`
	Counts  kanban.OrderedCounts `json:"counts"`
}

type kanbanImportSource struct {
	Board         any `json:"board"`
	ExportedAt    any `json:"exported_at"`
	HermesVersion any `json:"hermes_version"`
}

type kanbanImportResult struct {
	Board               string               `json:"board"`
	RequestedBoard      string               `json:"requested_board"`
	Renamed             bool                 `json:"renamed"`
	Name                string               `json:"name"`
	Path                string               `json:"path"`
	DBPath              string               `json:"db_path"`
	Source              kanbanImportSource   `json:"source"`
	Counts              kanban.OrderedCounts `json:"counts"`
	AttachmentsRestored int                  `json:"attachments_restored"`
	TasksParked         int                  `json:"tasks_parked"`
	Warnings            []string             `json:"warnings"`
	Activated           bool                 `json:"activated"`
}

// printPyJSON is kanban_output._print_json (indent=2, ensure_ascii=False).
func printPyJSON(w io.Writer, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(v)
	w.Write(buf.Bytes())
}

func cmdKanbanBoardsExport(c *Ctx) int {
	slug := strArg(c, "slug")
	if slug == "" {
		slug = kanban.CurrentBoard()
	}
	output := strArg(c, "output")
	if output == "" {
		output = slug + ".tar.gz"
	}
	res, err := exportKanbanBoard(slug, output, !boolArg(c, "no_attachments"), boolArg(c, "include_logs"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards export: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		printPyJSON(c.Stdout, res)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Exported board %s → %s\n  Size:        %s\n  Tasks:       %d\n  Comments:    %d\n  Attachments: %d\n"+
		"Import it with `hermes kanban boards import <archive>`.\n",
		kanban.PyRepr(res.Board), res.Archive, kanban.FormatBytes(res.Size),
		res.Counts.Get("tasks"), res.Counts.Get("task_comments"), res.Counts.Get("attachment_files"))
	return 0
}

func writePyJSONFile(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func openKanbanSQLite(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA busy_timeout=5000`); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func exportKanbanBoard(board, output string, includeAtt, includeLogs bool) (kanbanExportResult, error) {
	var res kanbanExportResult
	slug, err := kanban.NormalizeSlug(board)
	if err != nil {
		return res, err
	}
	if slug == "" {
		slug = kanban.CurrentBoard()
	}
	if !kanban.BoardExists(slug) {
		return res, fmt.Errorf("board %s does not exist", kanban.PyRepr(slug))
	}
	dbPath := kanban.DBPath(slug)
	if _, err := os.Stat(dbPath); err != nil {
		return res, fmt.Errorf("board %s has no database at %s", kanban.PyRepr(slug), dbPath)
	}
	base := strings.TrimSuffix(strings.TrimSuffix(expandUserPath(output), ".tar.gz"), ".tgz")
	if err := os.MkdirAll(filepath.Dir(base), 0o755); err != nil {
		return res, err
	}
	tmp, err := os.MkdirTemp("", "hermes-kanban-export-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, slug)
	if err := os.MkdirAll(staged, 0o755); err != nil {
		return res, err
	}
	snapPath := filepath.Join(staged, "kanban.db")
	// Online-backup equivalent: a consistent copy that includes -wal pages.
	src, err := openKanbanSQLite(dbPath)
	if err != nil {
		return res, err
	}
	_, err = src.Exec(`VACUUM INTO ?`, snapPath)
	src.Close()
	if err != nil {
		return res, err
	}
	snap, err := openKanbanSQLite(snapPath)
	if err != nil {
		return res, err
	}
	tx, err := snap.Begin()
	if err == nil {
		if err = kanban.ScrubLocalState(tx); err == nil {
			err = tx.Commit()
		} else {
			tx.Rollback()
		}
	}
	var counts kanban.OrderedCounts
	if err == nil {
		counts, err = kanban.CountRows(snap)
	}
	snap.Close()
	if err != nil {
		return res, err
	}
	for _, side := range []string{"-wal", "-shm", "-journal"} {
		os.Remove(snapPath + side)
	}

	meta := kanban.ReadMetadata(slug)
	meta.DefaultWorkdir = nil
	meta.ProjectID = nil
	if err := writePyJSONFile(filepath.Join(staged, "board.json"), boardJSONPayload(meta)); err != nil {
		return res, err
	}
	attachments, logs := 0, 0
	if includeAtt {
		if attachments, err = kanban.CopyRegularFiles(kanban.AttachmentsRoot(slug), filepath.Join(staged, "attachments")); err != nil {
			return res, err
		}
	}
	if includeLogs {
		if logs, err = kanban.CopyRegularFiles(kanban.WorkerLogsDir(slug), filepath.Join(staged, "logs")); err != nil {
			return res, err
		}
	}
	boardName := meta.Name
	if boardName == "" {
		boardName = slug
	}
	counts.Keys = append(counts.Keys, "attachment_files", "log_files")
	counts.Vals["attachment_files"] = attachments
	counts.Vals["log_files"] = logs
	manifest := struct {
		Format        string               `json:"format"`
		FormatVersion int                  `json:"format_version"`
		Board         string               `json:"board"`
		BoardName     string               `json:"board_name"`
		ExportedAt    int64                `json:"exported_at"`
		HermesVersion string               `json:"hermes_version"`
		Includes      map[string]bool      `json:"includes"`
		Counts        kanban.OrderedCounts `json:"counts"`
	}{kanban.ArchiveFormat, kanban.ArchiveFormatVersion, slug, boardName, kanban.NowUnix(), version.Version,
		map[string]bool{"attachments": includeAtt, "logs": includeLogs}, counts}
	if err := writePyJSONFile(filepath.Join(staged, "manifest.json"), manifest); err != nil {
		return res, err
	}
	archive, err := makeTarGz(base, tmp, slug, "")
	if err != nil {
		return res, err
	}
	st, err := os.Stat(archive)
	if err != nil {
		return res, err
	}
	return kanbanExportResult{Board: slug, Archive: archive, Size: st.Size(), Counts: counts}, nil
}

// boardJSONPayload is read_board_metadata minus db_path (official field order).
func boardJSONPayload(b kanban.Board) any {
	return struct {
		Slug           string `json:"slug"`
		Name           string `json:"name"`
		Description    string `json:"description"`
		Icon           string `json:"icon"`
		Color          string `json:"color"`
		DefaultWorkdir any    `json:"default_workdir"`
		ProjectID      any    `json:"project_id"`
		CreatedAt      any    `json:"created_at"`
		Archived       bool   `json:"archived"`
	}{b.Slug, b.Name, b.Description, b.Icon, b.Color, b.DefaultWorkdir, b.ProjectID, b.CreatedAt, b.Archived}
}

func expandUserPath(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if h, err := os.UserHomeDir(); err == nil {
			return h + p[1:]
		}
	}
	return p
}

func cmdKanbanBoardsImport(c *Ctx) int {
	res, err := importKanbanBoard(strArg(c, "archive"), strArg(c, "as_slug"), boolArg(c, "switch"))
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards import: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		printPyJSON(c.Stdout, res)
		return 0
	}
	w := c.Stdout
	fmt.Fprintf(w, "Imported board %s (%s).\n", kanban.PyRepr(res.Board), res.Name)
	if res.Renamed {
		fmt.Fprintf(w, "  Renamed from %s — that slug was taken.\n", kanban.PyRepr(res.RequestedBoard))
	}
	fmt.Fprintf(w, "  Path:  %s\n  Tasks: %d\n", res.Path, res.Counts.Get("tasks"))
	for _, warn := range res.Warnings {
		fmt.Fprintf(w, "  Note:  %s\n", warn)
	}
	if res.Activated {
		fmt.Fprintf(w, "  Active board is now %s.\n", kanban.PyRepr(res.Board))
	} else {
		fmt.Fprintf(w, "  Switch to it with `hermes kanban boards switch %s`.\n", res.Board)
	}
	return 0
}

// safeExtractNoSymlinks is archive_safe.safe_extract_targz(allow_symlinks=False).
func safeExtractNoSymlinks(ms []tarMember, dest string) error {
	for _, m := range ms {
		if _, err := normalizeArchiveParts(m.hdr.Name); err != nil {
			return err
		}
		if !isTarDir(m.hdr) && !isTarFile(m.hdr) {
			return fmt.Errorf("Unsupported archive member type: %s", m.hdr.Name)
		}
	}
	return safeExtractTarGz(ms, dest)
}

func readKanbanManifest(root string) (map[string]any, error) {
	path := filepath.Join(root, "manifest.json")
	if !lexists(path) {
		return nil, fmt.Errorf("archive is not a Hermes kanban board export (no manifest.json)")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	var v any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if perr := pyJSONDecodeError(text); perr != "" {
		return nil, fmt.Errorf("archive manifest is not valid JSON: %s", perr)
	}
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("archive manifest is not valid JSON: %v", err)
	}
	m, ok := v.(map[string]any)
	if !ok || m["format"] != kanban.ArchiveFormat {
		var f any
		if ok {
			f = m["format"]
		}
		return nil, fmt.Errorf("archive is not a Hermes kanban board export (format=%s)", pyReprValue(f))
	}
	ver := m["format_version"]
	n, isInt := pyIntValue(ver)
	if !isInt || n > kanban.ArchiveFormatVersion {
		return nil, fmt.Errorf("archive format version %s is newer than this Hermes understands (max %d) — update Hermes and retry",
			pyReprValue(ver), kanban.ArchiveFormatVersion)
	}
	return m, nil
}

// pyIntValue mirrors isinstance(v, int) (bool counts as int in Python).
func pyIntValue(v any) (int64, bool) {
	switch t := v.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case json.Number:
		if strings.ContainsAny(string(t), ".eE") {
			return 0, false
		}
		n, err := t.Int64()
		return n, err == nil
	}
	return 0, false
}

// pyReprValue is repr() of a json.loads value.
func pyReprValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return kanban.PyRepr(t)
	case json.Number:
		return string(t)
	case []any:
		parts := make([]string, len(t))
		for i, x := range t {
			parts[i] = pyReprValue(x)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		b, _ := json.Marshal(t)
		return string(b)
	}
	return fmt.Sprint(v)
}

// pyJSONDecodeError approximates json.JSONDecodeError's message ("" if valid).
func pyJSONDecodeError(text string) string {
	dec := json.NewDecoder(strings.NewReader(text))
	var v any
	err := dec.Decode(&v)
	pos := 0
	msg := "Expecting value"
	if err == nil {
		rest := text[dec.InputOffset():]
		trimmed := strings.TrimLeft(rest, " \t\n\r")
		if trimmed == "" {
			return ""
		}
		pos = int(dec.InputOffset()) + len(rest) - len(trimmed)
		msg = "Extra data"
	} else {
		pos = len(text) - len(strings.TrimLeft(text, " \t\n\r"))
		if se, ok := err.(*json.SyntaxError); ok && pos < len(text) && strings.ContainsRune("{[\"", rune(text[pos])) {
			pos = int(se.Offset) - 1
			if pos < 0 {
				pos = 0
			}
		}
	}
	prefix := text[:pos]
	char := utf8.RuneCountInString(prefix)
	line := strings.Count(prefix, "\n") + 1
	col := char + 1
	if i := strings.LastIndex(prefix, "\n"); i >= 0 {
		col = utf8.RuneCountInString(prefix[i+1:]) + 1
	}
	return fmt.Sprintf("%s: line %d column %d (char %d)", msg, line, col, char)
}

func readStagedBoardMeta(path string) map[string]any {
	data, err := os.ReadFile(path)
	if err != nil {
		return map[string]any{}
	}
	var v any
	if json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\ufeff")), &v) != nil {
		return map[string]any{}
	}
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// kanbanOrStr is str(v or "") for JSON values.
func kanbanOrStr(vals ...any) string {
	for _, v := range vals {
		switch t := v.(type) {
		case string:
			if t != "" {
				return t
			}
		case nil:
		case bool:
			if t {
				return "True"
			}
		case float64:
			if t != 0 {
				return fmt.Sprint(t)
			}
		case json.Number:
			if f, _ := t.Float64(); f != 0 {
				return string(t)
			}
		default:
			return fmt.Sprint(t)
		}
	}
	return ""
}

func moveTree(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copytreeFiltered(src, dst, func(string, string) bool { return false }); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func importKanbanBoard(archivePath, asSlug string, activate bool) (kanbanImportResult, error) {
	var res kanbanImportResult
	archive := expandUserPath(archivePath)
	if !lexists(archive) {
		return res, fmt.Errorf("archive not found: %s", archive)
	}
	ms, err := readTarGz(archive)
	if err != nil {
		return res, err
	}
	roots, err := archiveRootDirs(ms)
	if err != nil {
		return res, err
	}
	if len(roots) != 1 {
		return res, fmt.Errorf("a kanban board archive must contain exactly one top-level directory")
	}
	var archiveRoot string
	for r := range roots {
		archiveRoot = r
	}
	tmp, err := os.MkdirTemp("", "hermes-kanban-import-")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(tmp)
	if err := safeExtractNoSymlinks(ms, tmp); err != nil {
		return res, err
	}
	extracted := filepath.Join(tmp, archiveRoot)
	manifest, err := readKanbanManifest(extracted)
	if err != nil {
		return res, err
	}
	stagedDB := filepath.Join(extracted, "kanban.db")
	if st, err := os.Stat(stagedDB); err != nil || !st.Mode().IsRegular() {
		return res, fmt.Errorf("archive is missing kanban.db")
	}
	want := asSlug
	if want == "" {
		if s, ok := manifest["board"].(string); ok {
			want = s
		}
	}
	if want == "" {
		want = archiveRoot
	}
	requested, err := kanban.NormalizeSlug(want)
	if err != nil {
		return res, err
	}
	if requested == "" {
		return res, fmt.Errorf("cannot determine a board name from the archive — pass one explicitly with --as <slug>")
	}
	target := kanban.AvailableSlug(requested)
	stagedMeta := readStagedBoardMeta(filepath.Join(extracted, "board.json"))
	boardRoot := kanban.BoardDir(target)
	if err := os.MkdirAll(boardRoot, 0o755); err != nil {
		return res, err
	}
	if err := moveTree(stagedDB, filepath.Join(boardRoot, "kanban.db")); err != nil {
		return res, err
	}
	for _, tree := range []string{"attachments", "logs"} {
		src := filepath.Join(extracted, tree)
		if st, err := os.Stat(src); err == nil && st.IsDir() {
			if err := moveTree(src, filepath.Join(boardRoot, tree)); err != nil {
				return res, err
			}
		}
	}
	name := kanbanOrStr(stagedMeta["name"], manifest["board_name"], target)
	desc := kanbanOrStr(stagedMeta["description"])
	icon := kanbanOrStr(stagedMeta["icon"])
	color := kanbanOrStr(stagedMeta["color"])
	archived := false
	if _, err := kanban.WriteBoardMetadata(target, kanban.MetaPatch{Name: &name, Description: &desc, Icon: &icon, Color: &color, Archived: &archived}); err != nil {
		return res, err
	}
	if _, err := kanban.InitDB(target); err != nil {
		return res, err
	}
	db, err := openKanbanSQLite(kanban.DBPath(target))
	if err != nil {
		return res, err
	}
	stats, warnings, err := kanban.RelocateImportedRows(db, target)
	var counts kanban.OrderedCounts
	if err == nil {
		counts, err = kanban.CountRows(db)
	}
	db.Close()
	if err != nil {
		return res, err
	}
	if activate {
		if _, err := kanban.SetCurrentBoard(target); err != nil {
			return res, err
		}
	}
	return kanbanImportResult{
		Board: target, RequestedBoard: requested, Renamed: target != requested, Name: name,
		Path: kanban.BoardDir(target), DBPath: kanban.DBPath(target),
		Source:              kanbanImportSource{manifest["board"], manifest["exported_at"], manifest["hermes_version"]},
		Counts:              counts,
		AttachmentsRestored: stats.Attachments, TasksParked: stats.Parked,
		Warnings: warnings, Activated: activate,
	}, nil
}
