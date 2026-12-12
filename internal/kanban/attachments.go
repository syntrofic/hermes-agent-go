package kanban

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// AttachmentMaxBytes is official KANBAN_ATTACHMENT_MAX_BYTES (25 MiB).
const AttachmentMaxBytes = 25 * 1024 * 1024

// AttachmentTooLarge mirrors official AttachmentTooLarge.
type AttachmentTooLarge struct{ LimitMB int }

func (e AttachmentTooLarge) Error() string {
	return fmt.Sprintf("attachment exceeds %d MB limit", e.LimitMB)
}

// Attachment is a task_attachments row.
type Attachment struct {
	ID          int64
	TaskID      string
	Filename    string
	StoredPath  string
	ContentType *string
	Size        int64
	UploadedBy  *string
	CreatedAt   int64
}

// AttachmentsRoot is official attachments_root for the default/current board.
func AttachmentsRoot(board string) string {
	if v := strings.TrimSpace(os.Getenv("HERMES_KANBAN_ATTACHMENTS_ROOT")); v != "" {
		return expandUser(v)
	}
	s := slugOrDefault(board)
	if s == DefaultBoard {
		return filepath.Join(Home(), "kanban", "attachments")
	}
	return filepath.Join(BoardDir(s), "attachments")
}

// TaskAttachmentsDir is <root>/<task_id>/.
func TaskAttachmentsDir(taskID, board string) string {
	return filepath.Join(AttachmentsRoot(board), taskID)
}

// StoreAttachmentBytes is official store_attachment_bytes.
func StoreAttachmentBytes(db *sql.DB, taskID, filename string, data []byte, contentType, uploadedBy *string) (int64, error) {
	return StoreBoardAttachment(db, AttachmentsRoot(CurrentBoard()), taskID, filename, data, contentType, uploadedBy)
}

// StoreBoardAttachment uses an exclusive, rooted file creation so a collision
// or a symlink cannot overwrite another task's data.
func StoreBoardAttachment(db *sql.DB, root, taskID, filename string, data []byte, contentType, uploadedBy *string) (int64, error) {
	if len(data) > AttachmentMaxBytes {
		return 0, AttachmentTooLarge{LimitMB: AttachmentMaxBytes / (1024 * 1024)}
	}
	safe, err := safeAttachmentName(filename)
	if err != nil {
		return 0, err
	}
	if !filepath.IsLocal(taskID) || taskID == "." || filepath.Base(taskID) != taskID || strings.ContainsAny(taskID, "/\\") {
		return 0, fmt.Errorf("invalid task id")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return 0, err
	}
	if err = os.MkdirAll(abs, 0755); err != nil {
		return 0, err
	}
	dir, err := os.OpenRoot(abs)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	if err = dir.Mkdir(taskID, 0755); err != nil && !os.IsExist(err) {
		return 0, err
	}
	st, err := dir.Lstat(taskID)
	if err != nil {
		return 0, err
	}
	if !st.IsDir() {
		return 0, fmt.Errorf("invalid task attachment directory")
	}
	taskDir, err := dir.OpenRoot(taskID)
	if err != nil {
		return 0, err
	}
	defer taskDir.Close()
	// The CLI leaves an empty task directory on a missing ID. Check before
	// writing any file, then recheck in AddAttachment under the transaction.
	if err := requireTask(db, taskID); err != nil {
		return 0, err
	}
	stem, suffix, _ := strings.Cut(safe, ".")
	if suffix != "" {
		suffix = "." + suffix
	}
	for i := 0; ; i++ {
		name := safe
		if i > 0 {
			name = fmt.Sprintf("%s (%d)%s", stem, i, suffix)
		}
		f, err := taskDir.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return 0, err
		}
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		var id int64
		if err == nil {
			id, err = AddAttachment(db, taskID, name, filepath.Join(abs, taskID, name), contentType, int64(len(data)), uploadedBy)
		}
		if err != nil {
			_ = taskDir.Remove(name)
		}
		return id, err
	}
}

// AddAttachment is official add_attachment.
func AddAttachment(db *sql.DB, taskID, filename, storedPath string, contentType *string, size int64, uploadedBy *string) (int64, error) {
	if strings.TrimSpace(filename) == "" {
		return 0, fmt.Errorf("attachment filename is required")
	}
	if strings.TrimSpace(storedPath) == "" {
		return 0, fmt.Errorf("attachment stored_path is required")
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := requireTask(tx, taskID); err != nil {
		return 0, err
	}
	now := nowUnix()
	res, err := tx.Exec(`INSERT INTO task_attachments
		(task_id, filename, stored_path, content_type, size, uploaded_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		taskID, strings.TrimSpace(filename), storedPath, ptrStr(contentType), size, ptrStr(uploadedBy), now)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := AppendEvent(tx, taskID, "attached", map[string]any{
		"filename": strings.TrimSpace(filename), "size": size, "by": ptrStr(uploadedBy),
	}, nil); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// ListAttachments is official list_attachments.
func ListAttachments(db *sql.DB, taskID string) ([]Attachment, error) {
	rows, err := db.Query(`SELECT id, task_id, filename, stored_path, content_type, size, uploaded_by, created_at
		FROM task_attachments WHERE task_id = ? ORDER BY created_at ASC, id ASC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Attachment
	for rows.Next() {
		var a Attachment
		var ct, by sql.NullString
		if err := rows.Scan(&a.ID, &a.TaskID, &a.Filename, &a.StoredPath, &ct, &a.Size, &by, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.ContentType = scanNullString(ct)
		a.UploadedBy = scanNullString(by)
		out = append(out, a)
	}
	return out, nil
}

// DeleteAttachment is official delete_attachment.
func DeleteAttachment(db *sql.DB, attachmentID int64) (*Attachment, error) {
	return DeleteBoardAttachment(db, AttachmentsRoot(CurrentBoard()), attachmentID)
}

// DeleteBoardAttachment never follows stored_path to an arbitrary location.
// Imported boards can contain absolute paths from a different machine.
func DeleteBoardAttachment(db *sql.DB, root string, attachmentID int64) (*Attachment, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	att, err := getAttachmentTx(tx, attachmentID)
	if err != nil {
		return nil, err
	}
	if att == nil {
		return nil, nil
	}
	if _, err := tx.Exec(`DELETE FROM task_attachments WHERE id = ?`, attachmentID); err != nil {
		return nil, err
	}
	var one int
	err = tx.QueryRow(`SELECT 1 FROM task_attachments WHERE stored_path = ? LIMIT 1`, att.StoredPath).Scan(&one)
	hasRef := err == nil
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	if err := AppendEvent(tx, att.TaskID, "attachment_removed", map[string]any{"filename": att.Filename}, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if !hasRef {
		if rel, ok := AttachmentRelativePath(root, att.TaskID, att.Filename, att.StoredPath); ok {
			if dir, e := os.OpenRoot(root); e == nil {
				defer dir.Close()
				if st, e := dir.Lstat(rel); e == nil && st.Mode().IsRegular() {
					_ = dir.Remove(rel)
				}
			}
		}
	}
	return att, nil
}

// AttachmentRelativePath only accepts an ordinary file under this task.
func AttachmentRelativePath(root, taskID, name, stored string) (string, bool) {
	for _, part := range []string{taskID, name} {
		if part == "." || !filepath.IsLocal(part) || strings.ContainsAny(part, "/\\") {
			return "", false
		}
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	rel := filepath.Join(taskID, name)
	target := filepath.Join(root, rel)
	if filepath.Clean(stored) != target {
		real, err := filepath.EvalSymlinks(root)
		if err != nil || filepath.Join(real, rel) != filepath.Clean(stored) {
			return "", false
		}
	}
	for _, dir := range []string{root, filepath.Join(root, taskID)} {
		if info, e := os.Lstat(dir); e != nil || !info.IsDir() {
			return "", false
		}
	}
	return rel, true
}

func getAttachmentTx(db execQuerier, id int64) (*Attachment, error) {
	var a Attachment
	var ct, by sql.NullString
	err := db.QueryRow(`SELECT id, task_id, filename, stored_path, content_type, size, uploaded_by, created_at
		FROM task_attachments WHERE id = ?`, id).Scan(&a.ID, &a.TaskID, &a.Filename, &a.StoredPath, &ct, &a.Size, &by, &a.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.ContentType = scanNullString(ct)
	a.UploadedBy = scanNullString(by)
	return &a, nil
}

func safeAttachmentName(raw string) (string, error) {
	name := strings.ReplaceAll(raw, `\`, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.TrimSpace(name)
	var b strings.Builder
	for _, r := range name {
		if unicode.IsPrint(r) && r != 0 {
			b.WriteRune(r)
		}
	}
	name = strings.TrimSpace(b.String())
	name = strings.TrimLeft(name, ".")
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("invalid attachment filename")
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name, nil
}
