package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func (k *kanbanRequest) attachments() {
	if !k.taskExists() {
		return
	}
	if k.r.Method == "GET" {
		files, err := kanban.DashboardAttachments(k.db, k.id)
		k.result(kbRow{"attachments": files}, err)
		return
	}
	const maxBytes = kanban.AttachmentMaxBytes
	r := k.r
	r.Body = http.MaxBytesReader(k.w, r.Body, maxBytes+(1<<20))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		if strings.Contains(err.Error(), "too large") {
			k.fail(413, "attachment exceeds 25 MB limit")
		} else {
			k.fail(422, "Invalid file upload")
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, hdr, err := r.FormFile("file")
	if err != nil {
		k.fail(422, "file is required")
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	if len(data) > maxBytes {
		k.fail(413, "attachment exceeds 25 MB limit")
		return
	}
	owner := r.PostFormValue("uploaded_by")
	if owner == "" {
		owner = "dashboard"
	}
	var typ *string
	if v := hdr.Header.Get("Content-Type"); v != "" {
		typ = &v
	}
	root := kanban.AttachmentsRoot(k.board)
	if !kbPathSafe(root) {
		k.fail(400, "attachment path is unavailable")
		return
	}
	id, err := kanban.StoreBoardAttachment(k.db, root, k.id, hdr.Filename, data, typ, &owner)
	if err != nil {
		k.fail(400, err.Error())
		return
	}
	row, err := kanban.DashboardAttachment(k.db, id)
	k.result(kbRow{"attachment": row}, err)
}
func (k *kanbanRequest) attachment() {
	id, err := strconv.ParseInt(k.r.PathValue("attachment_id"), 10, 64)
	if err != nil {
		k.fail(422, "attachment_id must be an integer")
		return
	}
	root := kanban.AttachmentsRoot(k.board)
	if k.r.Method == "DELETE" {
		row, err := kanban.DeleteBoardAttachment(k.db, root, id)
		if row == nil && err == nil {
			k.fail(404, "attachment not found")
			return
		}
		k.result(kbRow{"ok": true, "id": id}, err)
		return
	}
	item, err := kanban.DashboardAttachment(k.db, id)
	if err != nil {
		k.fail(500, err.Error())
		return
	}
	if item == nil {
		k.fail(404, "attachment not found")
		return
	}
	name, _ := item["filename"].(string)
	stored, _ := item["stored_path"].(string)
	task, _ := item["task_id"].(string)
	rel, ok := kanban.AttachmentRelativePath(root, task, name, stored)
	if !ok {
		k.fail(404, "attachment file unavailable")
		return
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		k.fail(404, "attachment file unavailable")
		return
	}
	defer dir.Close()
	info, err := dir.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		k.fail(404, "attachment file missing on disk")
		return
	}
	f, err := dir.Open(rel)
	if err != nil {
		k.fail(404, "attachment file unavailable")
		return
	}
	defer f.Close()
	typ, _ := item["content_type"].(string)
	if _, _, err := mime.ParseMediaType(typ); err != nil {
		typ = "application/octet-stream"
	}
	k.w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	k.w.Header().Set("Content-Type", typ)
	k.w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(k.w, k.r, name, info.ModTime(), f)
}

func (k *kanbanRequest) log() {
	if !k.taskExists() {
		return
	}
	tail, ok := profileQueryInt(k.w, k.r, "tail", 0)
	if !ok {
		return
	}
	if k.r.URL.Query().Has("tail") && (tail < 1 || tail > 2000000) {
		k.fail(422, "tail must be between 1 and 2000000")
		return
	}
	if !filepath.IsLocal(k.id) || strings.ContainsAny(k.id, "/\\") || k.id == "." {
		k.fail(400, "invalid task id")
		return
	}
	path := kanban.WorkerLogPath(k.id, k.board)
	row := kbRow{"task_id": k.id, "path": path, "exists": false, "size_bytes": 0, "content": "", "truncated": false}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		k.send(row)
		return
	}
	if err != nil || !info.Mode().IsRegular() || !kbPathSafe(filepath.Dir(path)) {
		k.fail(404, "worker log unavailable")
		return
	}
	f, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		k.fail(404, "worker log unavailable")
		return
	}
	defer f.Close()
	truncated := tail > 0 && info.Size() > int64(tail)
	if truncated {
		if _, err = f.Seek(-int64(tail), io.SeekEnd); err != nil {
			k.fail(500, err.Error())
			return
		}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		k.fail(500, err.Error())
		return
	}
	if truncated {
		if i := bytes.IndexByte(data, '\n'); i >= 0 && i+1 < len(data) {
			data = data[i+1:]
		}
	}
	row["exists"] = true
	row["size_bytes"] = info.Size()
	row["truncated"] = truncated
	row["content"] = strings.TrimPrefix(string(data), "\ufeff")
	k.send(row)
}

func (k *kanbanRequest) run() {
	id, err := strconv.ParseInt(k.r.PathValue("run_id"), 10, 64)
	if err != nil {
		k.fail(422, "run_id must be an integer")
		return
	}
	run, err := kanban.DashboardRun(k.db, id)
	if err != nil {
		k.fail(500, err.Error())
		return
	}
	if run == nil {
		k.fail(404, fmt.Sprintf("run %d not found", id))
		return
	}
	if k.r.Method == "POST" {
		var body struct{ Reason *string }
		if !k.decode(&body) {
			return
		}
		if run["ended_at"] != nil {
			k.fail(409, fmt.Sprintf("run %d already ended", id))
			return
		}
		task, _ := run["task_id"].(string)
		ok, err := kanban.ReclaimRun(k.db, task, body.Reason, &id)
		if err != nil {
			k.fail(500, err.Error())
			return
		}
		if !ok {
			k.fail(409, fmt.Sprintf("cannot terminate run %d: task %s is no longer in a reclaimable state", id, task))
			return
		}
		k.send(kbRow{"ok": true, "run_id": id, "task_id": task})
		return
	}
	if strings.HasSuffix(k.r.URL.Path, "/inspect") {
		k.send(kanban.DashboardInspectRun(k.db, run))
		return
	}
	k.send(kbRow{"run": run})
}

// kanbanEvents tails a selected board from an optional replay cursor. A
// snapshot client omitting since starts at the tail, including on reconnect.
func (s *Server) kanbanEvents(w http.ResponseWriter, r *http.Request) {
	if code := s.wsUpgradeReject(r); code != 0 {
		s.wsReject(w, r, code)
		return
	}
	if !kanbanEnabled() {
		s.wsReject(w, r, WSCloseForbidden)
		return
	}
	slug, code, _ := kbBoardSlug(r.URL.Query().Get("board"), false)
	if code != 0 {
		s.wsReject(w, r, int(websocket.StatusPolicyViolation))
		return
	}
	db, _, err := kanban.OpenRW(slug)
	if err != nil {
		dashboardFailure(w, 500, "board unavailable")
		return
	}
	defer db.Close()
	cursor, err := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("since")), 10, 64)
	if err != nil {
		cursor, err = kanban.MaxEventID(db)
		if err != nil {
			dashboardFailure(w, 500, "board unavailable")
			return
		}
	}
	cursor = max(0, cursor)
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		for {
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		if !kanbanEnabled() {
			_ = conn.Close(websocket.StatusPolicyViolation, "plugin unavailable")
			return
		}
		if _, status, _ := kbBoardSlug(slug, true); status != 0 {
			_ = conn.Close(websocket.StatusPolicyViolation, "board unavailable")
			return
		}
		events, err := kanban.DashboardEvents(db, cursor)
		if err != nil {
			return
		}
		if len(events) == 0 {
			continue
		}
		cursor, _ = events[len(events)-1]["id"].(int64)
		data, err := json.Marshal(kbRow{"events": events, "cursor": cursor})
		if err != nil {
			return
		}
		timeout, stop := context.WithTimeout(ctx, 10*time.Second)
		err = conn.Write(timeout, websocket.MessageText, data)
		stop()
		if err != nil {
			return
		}
	}
}
