package cli

import (
	"bytes"

	"encoding/json"
	"fmt"
	"io"
	"os"

	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
	"github.com/syntrofic/hermes-agent-go/internal/kanbantransfer"
)

// Official hermes_cli/kanban_transfer.py + kanban_boards._cmd_boards_export/import.

func init() {
	Register("kanban boards export", cmdKanbanBoardsExport)
	Register("kanban boards import", cmdKanbanBoardsImport)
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
	res, err := kanbantransfer.Export(slug, output, !boolArg(c, "no_attachments"), boolArg(c, "include_logs"))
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

func importKanbanBoard(path, slug string, activate bool) (kanbantransfer.ImportResult, error) {
	return kanbantransfer.Import(path, slug, activate)
}
func pyJSONDecodeError(text string) string { return kanbantransfer.JSONDecodeError(text) }
