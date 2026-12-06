package cli

import (
	"fmt"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban boards create", cmdKanbanBoardsCreate)
	Register("kanban boards new", cmdKanbanBoardsCreate)
	Register("kanban boards rm", cmdKanbanBoardsRm)
	Register("kanban boards remove", cmdKanbanBoardsRm)
	Register("kanban boards delete", cmdKanbanBoardsDelete)
	Register("kanban boards switch", cmdKanbanBoardsSwitch)
	Register("kanban boards use", cmdKanbanBoardsSwitch)
	Register("kanban boards current", cmdKanbanBoardsShow)
	Register("kanban boards ls", cmdKanbanBoardsList)
	Register("kanban boards rename", cmdKanbanBoardsRename)
	Register("kanban boards set-default-workdir", cmdKanbanBoardsSetDefaultWorkdir)
}

func optStr(c *Ctx, key string) *string {
	v, ok := c.Args[key]
	if !ok || v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

// boardSlugArg is official _board_slug_arg. mustExist errors use exit 1; other
// validation errors use exit 2.
func boardSlugArg(c *Ctx, cmd string, mustExist bool) (string, int) {
	raw := strArg(c, "slug")
	normed, err := kanban.NormalizeSlug(raw)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards %s: %v\n", cmd, err)
		return "", 2
	}
	if mustExist {
		if normed == "" || !kanban.BoardExists(normed) {
			fmt.Fprintf(c.Stderr, "kanban boards %s: board %s does not exist\n", cmd, kanban.PyRepr(raw))
			return "", 1
		}
	} else if normed == "" {
		fmt.Fprintf(c.Stderr, "kanban boards %s: slug is required\n", cmd)
		return "", 2
	}
	return normed, 0
}

func cmdKanbanBoardsCreate(c *Ctx) int {
	normed, rc := boardSlugArg(c, "create", false)
	if rc != 0 {
		return rc
	}
	already := kanban.BoardExists(normed) && normed != kanban.DefaultBoard
	meta, err := kanban.CreateBoard(normed, kanban.MetaPatch{
		Name:           optStr(c, "name"),
		Description:    optStr(c, "description"),
		Icon:           optStr(c, "icon"),
		Color:          optStr(c, "color"),
		DefaultWorkdir: optStr(c, "default_workdir"),
	})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards create: %v\n", err)
		return 1
	}
	switched := boolArg(c, "switch")
	if switched {
		if _, err := kanban.SetCurrentBoard(meta.Slug); err != nil {
			fmt.Fprintf(c.Stderr, "kanban boards create: %v\n", err)
			return 1
		}
	}
	fmt.Fprint(c.Stdout, kanban.FormatCreate(meta, already, switched))
	return 0
}

func cmdKanbanBoardsRm(c *Ctx) int {
	// Official: boards_action == "delete" (the alias) is treated as rm --delete
	// even though the --delete flag lives only on the rm subparser. commandPath
	// may also canonicalize the alias to "kanban boards rm".
	force := boolArg(c, "delete") || strArg(c, "boards_action") == "delete"
	return runKanbanBoardsRm(c, force)
}

func cmdKanbanBoardsDelete(c *Ctx) int {
	// Official: `boards delete` is an alias that never sets args.delete
	// (that flag belongs to the rm subparser only) and is treated as rm --delete.
	return runKanbanBoardsRm(c, true)
}

func runKanbanBoardsRm(c *Ctx, forceDelete bool) int {
	res, err := kanban.RemoveBoard(strArg(c, "slug"), !forceDelete)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards rm: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, kanban.FormatRemove(res))
	return 0
}

func cmdKanbanBoardsSwitch(c *Ctx) int {
	normed, rc := boardSlugArg(c, "switch", false)
	if rc != 0 {
		return rc
	}
	if !kanban.BoardExists(normed) {
		fmt.Fprintf(c.Stderr, "kanban boards switch: board %s does not exist. Create it with `hermes kanban boards create %s`.\n",
			kanban.PyRepr(normed), normed)
		return 1
	}
	if kanban.ReadMetadata(normed).Archived {
		fmt.Fprintf(c.Stderr, "kanban boards switch: board %s is archived.\n", kanban.PyRepr(normed))
		return 1
	}
	if _, err := kanban.SetCurrentBoard(normed); err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards switch: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, kanban.FormatSwitch(normed))
	return 0
}

func cmdKanbanBoardsRename(c *Ctx) int {
	normed, rc := boardSlugArg(c, "rename", true)
	if rc != 0 {
		return rc
	}
	name := strArg(c, "name")
	meta, err := kanban.WriteBoardMetadata(normed, kanban.MetaPatch{Name: &name})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards rename: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, kanban.FormatRename(normed, meta.Name))
	return 0
}

func cmdKanbanBoardsSetDefaultWorkdir(c *Ctx) int {
	normed, rc := boardSlugArg(c, "set-default-workdir", true)
	if rc != 0 {
		return rc
	}
	meta, err := kanban.WriteBoardMetadata(normed, kanban.MetaPatch{DefaultWorkdir: optStr(c, "path")})
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban boards set-default-workdir: %v\n", err)
		return 1
	}
	fmt.Fprint(c.Stdout, kanban.FormatSetDefaultWorkdir(normed, meta.DefaultWorkdir))
	return 0
}
