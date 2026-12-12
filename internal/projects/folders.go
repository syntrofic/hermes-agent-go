package projects

import (
	"database/sql"
	"strings"
	"time"
)

func primary(tx *sql.Tx, id, path string) error {
	if _, err := tx.Exec("UPDATE project_folders SET is_primary=0 WHERE project_id=?", id); err != nil {
		return err
	}
	if path != "" {
		if _, err := tx.Exec("UPDATE project_folders SET is_primary=1 WHERE project_id=? AND path=?", id, path); err != nil {
			return err
		}
	}
	_, err := tx.Exec("UPDATE projects SET primary_path=? WHERE id=?", optional(path), id)
	return err
}
func (s *Store) AddFolder(id, path string, label *string, makePrimary bool) (string, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return "", err
	}
	err = s.write(func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM projects WHERE id=?)", id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ArgumentError("no such project: " + id)
		}
		if _, err := tx.Exec(`INSERT INTO project_folders(project_id,path,label,is_primary,added_at) VALUES(?,?,?,0,?) ON CONFLICT(project_id,path) DO UPDATE SET label=COALESCE(excluded.label,project_folders.label)`, id, norm, label, time.Now().Unix()); err != nil {
			return err
		}
		var has bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM project_folders WHERE project_id=? AND is_primary=1)", id).Scan(&has); err != nil {
			return err
		}
		if makePrimary || !has {
			return primary(tx, id, norm)
		}
		return nil
	})
	return norm, err
}
func (s *Store) RemoveFolder(id, path string) (bool, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return false, err
	}
	changed := false
	err = s.write(func(tx *sql.Tx) error {
		var wasPrimary bool
		err := tx.QueryRow("DELETE FROM project_folders WHERE project_id=? AND path=? RETURNING is_primary", id, norm).Scan(&wasPrimary)
		if err == sql.ErrNoRows {
			return nil
		}
		if err != nil {
			return err
		}
		changed = true
		if !wasPrimary {
			return nil
		}
		var next string
		err = tx.QueryRow("SELECT path FROM project_folders WHERE project_id=? ORDER BY added_at ASC LIMIT 1", id).Scan(&next)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		return primary(tx, id, next)
	})
	return changed && err == nil, err
}
func (s *Store) SetPrimary(id, path string) (bool, error) {
	norm, err := normalizePath(path)
	if err != nil {
		return false, err
	}
	var exists bool
	err = s.write(func(tx *sql.Tx) error {
		err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM project_folders WHERE project_id=? AND path=?)", id, norm).Scan(&exists)
		if err != nil || !exists {
			return err
		}
		return primary(tx, id, norm)
	})
	return exists && err == nil, err
}
func (s *Store) ForPath(path string, archived bool) (*Project, error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil
	}
	target, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	rows, err := s.Query("SELECT f.project_id,f.path FROM project_folders f JOIN projects p ON p.id=f.project_id WHERE (? OR p.archived=0)", archived)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	best, id := 0, ""
	for rows.Next() {
		var owner, folder string
		if err := rows.Scan(&owner, &folder); err != nil {
			return nil, err
		}
		if len(folder) > best && (target == folder || strings.HasPrefix(target, strings.TrimRight(folder, "/\\")+"/")) {
			best, id = len(folder), owner
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if id == "" {
		return nil, nil
	}
	return s.Get(id)
}

// PrimaryPath also covers old rows created before primary_path was added.
func (p Project) PrimaryPath() string {
	if p.Primary != nil && *p.Primary != "" {
		return *p.Primary
	}
	for _, f := range p.Folders {
		if f.Primary {
			return f.Path
		}
	}
	if len(p.Folders) > 0 {
		return p.Folders[0].Path
	}
	return ""
}

func (s *Store) ByPrimaryPath(path string, archived bool) (*Project, error) {
	target, err := normalizePath(path)
	if err != nil {
		return nil, err
	}
	all, err := s.List(archived)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		raw := p.PrimaryPath()
		if raw == "" {
			continue
		}
		norm, err := normalizePath(raw)
		if err != nil {
			return nil, err
		}
		if norm == target {
			return &p, nil
		}
	}
	return nil, nil
}

// Resolve accepts desktop display names in addition to IDs and slugs.
// Exact matches take precedence over earlier case-insensitive matches.
func (s *Store) Resolve(token string) (*Project, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	all, err := s.List(true)
	if err != nil {
		return nil, err
	}
	var fallback *Project
	for _, p := range all {
		if token == p.ID || token == p.Slug || token == p.Name {
			return &p, nil
		}
		if fallback == nil && (strings.EqualFold(p.Slug, token) || strings.EqualFold(p.Name, token)) {
			fallback = &p
		}
	}
	return fallback, nil
}
