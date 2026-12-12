package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func exportMarkdown(c *Ctx, db *store.DB, ids []string, format, output string, single bool) int {
	if output == "" {
		output = filepath.Join(home.Dir(), "session-exports")
	} else {
		output = filepath.Clean(expandUser(output))
	}
	opts := store.MarkdownOptions{
		OutputDir: output, Format: format,
		Redact: boolArg(c, "redact"), Force: boolArg(c, "force"),
	}
	var root string
	if single {
		root = ids[0]
	}
	remove := boolArg(c, "delete_after_verified")
	if remove {
		// Both --yes and a resolved --session-id are required before this
		// point. Export every row the ordinary delete would cascade through.
		var err error
		ids, err = db.ExportDeleteTargets(root)
		if err != nil {
			return sessionExportError(c, err)
		}
	}
	var exports []*store.MarkdownExport
	count := 0
	for _, id := range ids {
		opts.Logical = strArg(c, "lineage") == "logical" && (!single || id == root)
		item, err := db.ExportMarkdown(id, opts)
		if errors.Is(err, os.ErrExist) {
			var pathError *os.PathError
			path := err.Error()
			if errors.As(err, &pathError) {
				path = pathError.Path
			}
			if single {
				fmt.Fprintf(c.Stdout, "Export already exists: %s. Pass --force to overwrite.\n", path)
				return 1
			}
			fmt.Fprintf(c.Stdout, "Skipping existing export: %s. Pass --force to overwrite.\n", path)
			continue
		}
		if err != nil {
			return sessionExportError(c, err)
		}
		if item == nil {
			if single {
				fmt.Fprintf(c.Stdout, "Session '%s' disappeared during export; nothing was deleted.\n", id)
				return 1
			}
			continue
		}
		exports = append(exports, item)
		count += item.MessageCount
	}
	n := len(exports)
	if !single {
		fmt.Fprintf(c.Stdout, "Exported %d session(s) to %s\n", n, output)
		return 0
	}
	if n == 1 {
		output = exports[0].Path
	}
	fmt.Fprintf(c.Stdout, "Exported %d session%s (%d message%s) to %s\n", n, plural(n), count, plural(count), output)
	if !remove {
		return 0
	}

	// The selection and file writes above never open a writer.
	writer, err := store.Open(db.Path)
	if err != nil {
		return sessionExportError(c, err)
	}
	defer writer.Close()
	removed, err := writer.DeleteVerifiedExports(root, exports)
	var guarded *store.ErrSessionWriteGuarded
	var refused *store.AuthorityRefusal
	switch {
	case errors.As(err, &guarded), errors.As(err, &refused):
		fmt.Fprintf(c.Stdout, "Exported, but not deleted: %v\n", err)
		return 1
	case err != nil:
		fmt.Fprintln(c.Stdout, err)
		return 1
	case len(removed) == 0:
		fmt.Fprintf(c.Stdout, "Exported, but session '%s' was not deleted because its history or delegate set changed after export.\n", root)
		return 1
	}
	store.RemoveSessionFiles(filepath.Join(home.Dir(), "sessions"), removed)
	suffix := ""
	if n > 1 {
		suffix = fmt.Sprintf(" and %d delegate session%s", n-1, plural(n-1))
	}
	fmt.Fprintf(c.Stdout, "Deleted exported session '%s'%s.\n", root, suffix)
	return 0
}
