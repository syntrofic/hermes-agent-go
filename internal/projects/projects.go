// Package projects manages the v0.23.6 per-profile projects.db.
package projects

import (
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

// ArgumentError corresponds to a projects_db ValueError.
type ArgumentError string

func (err ArgumentError) Error() string { return string(err) }

type Store struct{ *sql.DB }
type Folder struct {
	Path    string  `json:"path"`
	Label   *string `json:"label"`
	Primary bool    `json:"is_primary"`
	AddedAt int64   `json:"added_at"`
}
type Project struct {
	ID          string   `json:"id"`
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description *string  `json:"description"`
	Icon        *string  `json:"icon"`
	Color       *string  `json:"color"`
	Board       *string  `json:"board_slug"`
	Primary     *string  `json:"primary_path"`
	Archived    bool     `json:"archived"`
	CreatedAt   int64    `json:"created_at"`
	Folders     []Folder `json:"folders"`
}
type CreateOptions struct {
	Name, Slug, Board, Primary string
	Description, Color, Icon   *string
	Folders                    []string
	AllowDuplicatePath         bool
}
type UpdateOptions struct{ Name, Description, Icon, Color, Board *string }

func Open(home string) (*Store, error) {
	path, err := filepath.Abs(filepath.Join(home, "projects.db"))
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"}
	db, err := sql.Open("sqlite", dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_, err = db.Exec("PRAGMA journal_mode=DELETE")
	}
	if err == nil {
		_, err = db.Exec(schema)
	}
	if err == nil {
		for _, col := range []string{"board_slug", "primary_path", "icon", "color"} {
			var n int
			err = db.QueryRow("SELECT COUNT(*) FROM pragma_table_info('projects') WHERE name=?", col).Scan(&n)
			if err != nil {
				break
			}
			if n == 0 {
				_, err = db.Exec("ALTER TABLE projects ADD COLUMN " + col + " TEXT")
				if err != nil && !strings.Contains(err.Error(), "duplicate column") {
					break
				}
				err = nil
			}
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db}, nil
}

var (
	slugChars   = regexp.MustCompile("[^a-z0-9]+")
	validSlug   = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")
	branchChars = regexp.MustCompile("[^a-z0-9._-]+")
)

func slugify(name string) string {
	s := strings.Trim(slugChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-"), "-_")
	if s == "" {
		return "project"
	}
	return strings.Trim(s[:min(64, len(s))], "-_")
}
func normalizeSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s != "" && !validSlug.MatchString(s) {
		return "", ArgumentError(fmt.Sprintf("invalid project slug '%s': must be 1-64 chars, lowercase alphanumerics / hyphens / underscores, not starting with '-' or '_'", raw))
	}
	return s, nil
}
func normalizePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	}
	p, err := filepath.Abs(path)
	if norm := strings.TrimRight(p, "/\\"); norm != "" {
		p = norm
	}
	return p, err
}
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
func (s *Store) write(fn func(*sql.Tx) error) error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

const selection = "SELECT id,slug,name,description,icon,color,board_slug,primary_path,archived,created_at FROM projects"

func (s *Store) read(where string, args ...any) ([]Project, error) {
	rows, err := s.Query(selection+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		if err = rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Description, &p.Icon, &p.Color, &p.Board, &p.Primary, &p.Archived, &p.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		fs, err := s.Query("SELECT path,label,is_primary,added_at FROM project_folders WHERE project_id=? ORDER BY is_primary DESC,added_at ASC", out[i].ID)
		if err != nil {
			return nil, err
		}
		out[i].Folders = []Folder{}
		for fs.Next() {
			var f Folder
			if err = fs.Scan(&f.Path, &f.Label, &f.Primary, &f.AddedAt); err != nil {
				fs.Close()
				return nil, err
			}
			out[i].Folders = append(out[i].Folders, f)
		}
		if err = fs.Err(); err != nil {
			fs.Close()
			return nil, err
		}
		fs.Close()
	}
	return out, nil
}
func (s *Store) Get(ref string) (*Project, error) {
	ps, err := s.read(" WHERE id=? OR slug=? ORDER BY (id=?) DESC LIMIT 1", ref, strings.ToLower(ref), ref)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}
func (s *Store) List(archived bool) ([]Project, error) {
	where := ""
	if !archived {
		where = " WHERE archived=0"
	}
	return s.read(where + " ORDER BY created_at ASC")
}
func (s *Store) Create(opts CreateOptions) (string, error) {
	name := strings.TrimSpace(opts.Name)
	if name == "" {
		return "", ArgumentError("project name must not be empty")
	}
	slug, err := normalizeSlug(opts.Slug)
	if err != nil {
		return "", err
	}
	if slug == "" {
		slug = slugify(name)
	}
	board, err := normalizeSlug(opts.Board)
	if err != nil {
		return "", err
	}
	paths := []string{}
	seen := map[string]bool{}
	for _, f := range opts.Folders {
		p, err := normalizePath(f)
		if err != nil {
			return "", err
		}
		if !seen[p] {
			paths = append(paths, p)
			seen[p] = true
		}
	}
	primary := ""
	if opts.Primary != "" {
		primary, err = normalizePath(opts.Primary)
		if err != nil {
			return "", err
		}
		if !seen[primary] {
			paths = append([]string{primary}, paths...)
		}
	} else if len(paths) > 0 {
		primary = paths[0]
	}
	var raw [4]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := "p_" + hex.EncodeToString(raw[:])
	now := time.Now().Unix()
	err = s.write(func(tx *sql.Tx) error {
		if primary != "" && !opts.AllowDuplicatePath {
			var pid, other string
			err := tx.QueryRow(`SELECT id,slug FROM projects p WHERE archived=0 AND COALESCE(NULLIF(primary_path,''),(SELECT path FROM project_folders f WHERE f.project_id=p.id ORDER BY is_primary DESC,added_at ASC LIMIT 1))=? ORDER BY created_at LIMIT 1`, primary).Scan(&pid, &other)
			if err == nil {
				return ArgumentError(fmt.Sprintf("folder already belongs to project '%s' (%s); switch to it instead of creating a duplicate", other, pid))
			}
			if err != sql.ErrNoRows {
				return err
			}
		}
		candidate := slug
		for n := 2; ; n++ {
			var used int
			if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM projects WHERE slug=?)", candidate).Scan(&used); err != nil {
				return err
			}
			if used == 0 {
				break
			}
			suffix := fmt.Sprintf("-%d", n)
			candidate = strings.TrimRight(slug[:min(len(slug), 64-len(suffix))], "-_") + suffix
		}
		if _, err := tx.Exec(`INSERT INTO projects(id,slug,name,description,icon,color,board_slug,primary_path,created_at,archived) VALUES(?,?,?,?,?,?,?,?,?,0)`, id, candidate, name, opts.Description, opts.Icon, opts.Color, optional(board), optional(primary), now); err != nil {
			return err
		}
		for _, p := range paths {
			if _, err := tx.Exec("INSERT INTO project_folders(project_id,path,label,is_primary,added_at) VALUES(?,?,NULL,?,?)", id, p, p == primary, now); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return id, nil
}

func (s *Store) Update(id string, opts UpdateOptions) (bool, error) {
	var fields []string
	var vals []any
	for _, f := range []struct {
		col string
		val *string
	}{{"name", opts.Name}, {"description", opts.Description}, {"icon", opts.Icon}, {"color", opts.Color}, {"board_slug", opts.Board}} {
		if f.val == nil {
			continue
		}
		v := *f.val
		switch f.col {
		case "name":
			v = strings.TrimSpace(v)
			if v == "" {
				return false, ArgumentError("project name must not be empty")
			}
		case "board_slug":
			slug, err := normalizeSlug(v)
			if err != nil {
				return false, err
			}
			v = slug
		}
		fields = append(fields, f.col+"=?")
		if f.col == "description" {
			vals = append(vals, v)
		} else {
			vals = append(vals, optional(v))
		}
	}
	if len(fields) == 0 {
		return false, nil
	}
	return s.change("UPDATE projects SET "+strings.Join(fields, ",")+" WHERE id=?", append(vals, id)...)
}
func (s *Store) change(query string, args ...any) (bool, error) {
	res, err := s.Exec(query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}
func (s *Store) Archive(id string, value bool) (bool, error) {
	return s.change("UPDATE projects SET archived=? WHERE id=?", value, id)
}
func (s *Store) Delete(id string) (bool, error) {
	return s.change("DELETE FROM projects WHERE id=?", id)
}
func (s *Store) SetActive(id string) error {
	if id == "" {
		_, err := s.Exec("DELETE FROM project_meta WHERE key='active_id'")
		return err
	}
	_, err := s.Exec("INSERT INTO project_meta(key,value) VALUES('active_id',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", id)
	return err
}
func (s *Store) ActiveID() (string, error) {
	var id string
	err := s.QueryRow("SELECT value FROM project_meta WHERE key='active_id'").Scan(&id)
	if err == sql.ErrNoRows {
		err = nil
	}
	return id, err
}
func (p Project) Branch(taskID, title string) string {
	slug := p.Slug
	if slug == "" {
		slug = slugify(p.Name)
	}
	base := slug + "/" + taskID
	tail := strings.Trim(branchChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(title)), "-"), "-")
	tail = strings.Trim(tail[:min(40, len(tail))], "-")
	if tail != "" {
		base += "-" + tail
	}
	return base
}
