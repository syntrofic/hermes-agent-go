package kanban

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type UnverifiedCards []string

func (e UnverifiedCards) Error() string {
	return "completion blocked: unverified cards: " + strings.Join(e, ", ")
}

func verifyCreatedCards(tx *sql.Tx, id string, claimed []string) ([]string, error) {
	var accepted, missing []string
	seen := map[string]bool{}
	for _, card := range claimed {
		card = strings.TrimSpace(card)
		if card == "" || seen[card] {
			continue
		}
		seen[card] = true
		var trusted bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks t JOIN tasks c ON c.id=? WHERE t.id=?
      AND c.created_by IS NOT NULL AND ((t.assignee<>'' AND c.created_by=t.assignee) OR c.created_by=t.id
      OR EXISTS(SELECT 1 FROM task_links WHERE parent_id=t.id AND child_id=c.id)))`, card, id).Scan(&trusted)
		if err != nil {
			return nil, err
		}
		if trusted {
			accepted = append(accepted, card)
		} else {
			missing = append(missing, card)
		}
	}
	if len(missing) > 0 {
		return nil, UnverifiedCards(missing)
	}
	return accepted, nil
}

type ArtifactError string

func (e ArtifactError) Error() string { return string(e) }

// The transaction owns the new rows. Keep exclusive handles to just the new
// copies until commit, so a failed handoff can never remove an existing file.
type stagedCopies struct {
	dir       *os.Root
	names     []string
	committed bool
}

func (s *stagedCopies) close() {
	if s.dir == nil {
		return
	}
	defer s.dir.Close()
	if !s.committed {
		for _, name := range s.names {
			_ = s.dir.Remove(name)
		}
	}
}
func (s *stagedCopies) open(root, id string) error {
	if s.dir != nil {
		return nil
	}
	if !filepath.IsLocal(id) || id == "." || filepath.Base(id) != id {
		return fmt.Errorf("invalid task id")
	}
	if err := os.MkdirAll(root, 0755); err != nil {
		return err
	}
	base, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer base.Close()
	if err = base.Mkdir(id, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := base.Lstat(id)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("invalid task attachment directory")
	}
	s.dir, err = base.OpenRoot(id)
	return err
}

func (s *stagedCopies) copy(src *os.File, filename string) (string, int64, error) {
	suffix := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, suffix)
	if stem == "" {
		stem = filename
		suffix = ""
	}
	for i := 0; ; i++ {
		name := filename
		if i != 0 {
			name = fmt.Sprintf("%s_%d%s", stem, i, suffix)
		}
		out, err := s.dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", 0, err
		}
		s.names = append(s.names, name)
		n, err := io.Copy(out, io.LimitReader(src, AttachmentMaxBytes+1))
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
		if n > AttachmentMaxBytes {
			return "", 0, AttachmentTooLarge{AttachmentMaxBytes >> 20}
		}
		return name, n, err
	}
}

func stageHandoff(tx *sql.Tx, id, root, author string, metadata map[string]any, files *stagedCopies) (map[string]any, error) {
	if metadata == nil {
		return nil, nil
	}
	clean := map[string]any{}
	for k, v := range metadata {
		if k != "_staged_artifacts" {
			clean[k] = v
		}
	}
	raw, _ := metadata["artifacts"].([]any)
	if strs, ok := metadata["artifacts"].([]string); ok {
		for _, p := range strs {
			raw = append(raw, p)
		}
	}
	if len(raw) == 0 {
		return clean, nil
	}
	var workspace string
	if err := tx.QueryRow("SELECT COALESCE(workspace_path,'') FROM tasks WHERE id=? AND workspace_kind='scratch'", id).Scan(&workspace); err != nil {
		if err == sql.ErrNoRows {
			return clean, nil
		}
		return nil, err
	}
	if workspace == "" {
		workspace = filepath.Join(WorkspacesRoot(""), id)
	}
	if !isManagedScratchPath(workspace) {
		return clean, nil
	}
	if root == "" {
		root = AttachmentsRoot(CurrentBoard())
	}
	originalWorkspace := workspace
	if real, err := filepath.EvalSymlinks(workspace); err == nil {
		workspace = real
	}
	paths := []any{}
	for _, item := range raw {
		p, ok := item.(string)
		p = strings.TrimSpace(p)
		if !ok || p == "" {
			continue
		}
		src, err := filepath.Abs(expandUser(p))
		if err != nil {
			return nil, ArtifactError(err.Error())
		}
		if real, err := filepath.EvalSymlinks(src); err == nil {
			src = real
		} else if rel, relErr := filepath.Rel(originalWorkspace, src); relErr == nil && filepath.IsLocal(rel) {
			// A missing child cannot be canonicalized, even when its parent
			// resolves through an alias such as macOS /var -> /private/var.
			return nil, ArtifactError("declared scratch artifact is unavailable or not a regular file: " + p)
		}
		rel, err := filepath.Rel(workspace, src)
		if err != nil || !filepath.IsLocal(rel) {
			paths = append(paths, p)
			continue
		}
		info, err := os.Stat(src)
		if err != nil || !info.Mode().IsRegular() {
			return nil, ArtifactError("declared scratch artifact is unavailable or not a regular file: " + p)
		}
		if info.Size() > AttachmentMaxBytes {
			return nil, ArtifactError(fmt.Sprintf("declared scratch artifact exceeds the %d-byte limit: %s", AttachmentMaxBytes, p))
		}
		if err := files.open(root, id); err != nil {
			return nil, ArtifactError(err.Error())
		}
		in, err := os.OpenInRoot(workspace, rel)
		if err != nil {
			return nil, ArtifactError(err.Error())
		}
		name, size, err := files.copy(in, filepath.Base(src))
		in.Close()
		if err != nil {
			return nil, ArtifactError(fmt.Sprintf("could not preserve declared scratch artifact %s: %v", p, err))
		}
		path, err := filepath.Abs(filepath.Join(root, id, name))
		if err != nil {
			return nil, err
		}
		if _, err = tx.Exec(`INSERT INTO task_attachments(task_id,filename,stored_path,content_type,size,created_at,uploaded_by) VALUES(?,?,?,NULL,?,?,?)`, id, name, path, size, nowUnix(), author); err != nil {
			return nil, err
		}
		if err = AppendEvent(tx, id, "attached", map[string]any{"filename": name, "size": size, "by": author}, nil); err != nil {
			return nil, err
		}
		paths = append(paths, path)
	}
	if len(files.names) > 0 {
		clean["artifacts"] = paths
	}
	return clean, nil
}
