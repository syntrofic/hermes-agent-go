package cli

import (
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func init() {
	Register("kanban attach", cmdKanbanAttach)
	Register("kanban attachments", cmdKanbanAttachments)
	Register("kanban attach-rm", cmdKanbanAttachRm)
}

func cmdKanbanAttach(c *Ctx) int {
	tid := strArg(c, "task_id")
	_ = workerRunIDFor(tid)
	src := expandUserPath(strArg(c, "path"))
	st, err := os.Stat(src)
	if err != nil || !st.Mode().IsRegular() {
		fmt.Fprintf(c.Stderr, "kanban: no such file: %s\n", src)
		return 1
	}
	data, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	name := strArg(c, "name")
	if name == "" {
		name = filepath.Base(src)
	}
	var contentType *string
	if s := strArg(c, "content_type"); s != "" {
		contentType = &s
	} else if ct := mime.TypeByExtension(filepath.Ext(name)); ct != "" {
		// Official mimetypes.guess_type returns bare type (no charset=).
		if i := strings.IndexByte(ct, ';'); i >= 0 {
			ct = strings.TrimSpace(ct[:i])
		}
		contentType = &ct
	}
	author := strArg(c, "author")
	if author == "" {
		author = kanban.ProfileAuthor()
	}
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	id, err := kanban.StoreAttachmentBytes(db, tid, name, data, contentType, &author)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Attached %s to %s (attachment %d, %d bytes)\n", name, tid, id, len(data))
	return 0
}

func cmdKanbanAttachments(c *Ctx) int {
	tid := strArg(c, "task_id")
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	if _, ok := kanban.GetTask(db, tid); !ok {
		fmt.Fprintf(c.Stderr, "no such task: %s\n", tid)
		return 1
	}
	atts, err := kanban.ListAttachments(db, tid)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if boolArg(c, "json") {
		type row struct {
			ID          int64   `json:"id"`
			TaskID      string  `json:"task_id"`
			Filename    string  `json:"filename"`
			StoredPath  string  `json:"stored_path"`
			ContentType *string `json:"content_type"`
			Size        int64   `json:"size"`
			UploadedBy  *string `json:"uploaded_by"`
			CreatedAt   int64   `json:"created_at"`
		}
		out := make([]row, 0, len(atts))
		for _, a := range atts {
			out = append(out, row{
				ID: a.ID, TaskID: a.TaskID, Filename: a.Filename, StoredPath: a.StoredPath,
				ContentType: a.ContentType, Size: a.Size, UploadedBy: a.UploadedBy, CreatedAt: a.CreatedAt,
			})
		}
		enc := json.NewEncoder(c.Stdout)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(out)
		return 0
	}
	if len(atts) == 0 {
		fmt.Fprintf(c.Stdout, "No attachments on %s\n", tid)
		return 0
	}
	fmt.Fprintf(c.Stdout, "Attachments on %s:\n", tid)
	for _, a := range atts {
		ct := "-"
		if a.ContentType != nil && *a.ContentType != "" {
			ct = *a.ContentType
		}
		by := "-"
		if a.UploadedBy != nil && *a.UploadedBy != "" {
			by = *a.UploadedBy
		}
		fmt.Fprintf(c.Stdout, "  [%d] %s  (%d bytes, %s, by %s)\n", a.ID, a.Filename, a.Size, ct, by)
		fmt.Fprintf(c.Stdout, "        %s\n", a.StoredPath)
	}
	return 0
}

func cmdKanbanAttachRm(c *Ctx) int {
	id := int64(intArg(c, "attachment_id", 0))
	db, _, err := kanban.OpenRW("")
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: could not initialize database: %v\n", err)
		return 1
	}
	defer db.Close()
	removed, err := kanban.DeleteAttachment(db, id)
	if err != nil {
		fmt.Fprintf(c.Stderr, "kanban: %v\n", err)
		return 1
	}
	if removed == nil {
		fmt.Fprintf(c.Stderr, "no such attachment: %d\n", id)
		return 1
	}
	fmt.Fprintf(c.Stdout, "Deleted attachment %d (%s) from %s\n", id, removed.Filename, removed.TaskID)
	return 0
}

func expandUserPath(p string) string {
	if len(p) >= 2 && p[:2] == "~/" {
		h, err := os.UserHomeDir()
		if err == nil && h != "" {
			return filepath.Join(h, p[2:])
		}
	}
	return p
}
