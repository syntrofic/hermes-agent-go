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
	if len(data) > AttachmentMaxBytes {
		return 0, AttachmentTooLarge{LimitMB: AttachmentMaxBytes / (1024 * 1024)}
	}
	safe, err := safeAttachmentName(filename)
	if err != nil {
		return 0, err
	}
	destDir := TaskAttachmentsDir(taskID, "")
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return 0, err
	}
	destPath := collisionFreePath(destDir, safe)
	if err := os.WriteFile(destPath, data, 0o644); err != nil {
		return 0, err
	}
	abs, err := filepath.Abs(destPath)
	if err != nil {
		abs = destPath
	}
	id, err := AddAttachment(db, taskID, filepath.Base(destPath), abs, contentType, int64(len(data)), uploadedBy)
	if err != nil {
		_ = os.Remove(destPath)
		return 0, err
	}
	return id, nil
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
	if err := AppendEvent(tx, att.TaskID, "attachment_removed", map[string]any{"filename": att.Filename}, nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if !hasRef {
		_ = os.Remove(att.StoredPath)
	}
	return att, nil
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

func collisionFreePath(destDir, safeName string) string {
	stem, ext, ok := strings.Cut(safeName, ".")
	if !ok {
		stem, ext = safeName, ""
	} else {
		// partition only on first dot like Python
		rest := safeName[len(stem)+1:]
		ext = "." + rest
	}
	candidate := safeName
	for n := 1; ; n++ {
		p := filepath.Join(destDir, candidate)
		if _, err := os.Stat(p); os.IsNotExist(err) {
			return p
		}
		if ext == "" {
			candidate = fmt.Sprintf("%s (%d)", stem, n)
		} else {
			candidate = fmt.Sprintf("%s (%d)%s", stem, n, ext)
		}
	}
}
