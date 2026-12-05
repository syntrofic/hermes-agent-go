// Package kanban implements a read-only subset of official hermes kanban
// board discovery (filesystem metadata + optional SQLite task counts).
// Mutating verbs (create/switch/rm/…) stay unimplemented in the CLI.
package kanban

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// DefaultBoard is official DEFAULT_BOARD.
const DefaultBoard = "default"

var boardSlugRE = regexp.MustCompile(`^[a-z0-9][a-z0-9\-_]{0,63}$`)

// Home is official kanban_home: HERMES_KANBAN_HOME else get_default_hermes_root.
func Home() string {
	if v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_HOME")); v != "" {
		return expandUser(v)
	}
	return home.DefaultRoot()
}

func expandUser(p string) string {
	if strings.HasPrefix(p, "~/") {
		h, err := os.UserHomeDir()
		if err == nil && h != "" {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}

// BoardsRoot is <home>/kanban/boards.
func BoardsRoot() string { return filepath.Join(Home(), "kanban", "boards") }

// CurrentBoardPath is <home>/kanban/current.
func CurrentBoardPath() string { return filepath.Join(Home(), "kanban", "current") }

// BoardDir is <home>/kanban/boards/<slug>.
func BoardDir(slug string) string {
	return filepath.Join(BoardsRoot(), slugOrDefault(slug))
}

// DBPath is official kanban_db_path without HERMES_KANBAN_DB pin (fixture-safe).
func DBPath(slug string) string {
	s := slugOrDefault(slug)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban.db")
	}
	return filepath.Join(BoardDir(s), "kanban.db")
}

// MetadataPath is board.json under the board dir.
func MetadataPath(slug string) string {
	return filepath.Join(BoardDir(slug), "board.json")
}

func normalizeSlug(slug string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(slug))
	if s == "" {
		return "", nil
	}
	if !boardSlugRE.MatchString(s) {
		return "", errInvalidSlug(slug)
	}
	return s, nil
}

type errInvalidSlug string

func (e errInvalidSlug) Error() string {
	return "invalid board slug '" + string(e) + "': must be 1-64 chars, lowercase alphanumerics / hyphens / underscores, not starting with '-' or '_'"
}

func slugOrDefault(board string) string {
	s, err := normalizeSlug(board)
	if err != nil || s == "" {
		return DefaultBoard
	}
	return s
}

func underDir(root, path string) bool {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rootAbs = filepath.Clean(rootAbs)
	pathAbs = filepath.Clean(pathAbs)
	sep := string(os.PathSeparator)
	return pathAbs == rootAbs || strings.HasPrefix(pathAbs, rootAbs+sep)
}
