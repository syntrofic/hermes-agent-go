package kanban

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestScratchHandoffAtomicity(t *testing.T) {
	for _, action := range []string{"complete", "review"} {
		t.Run(action, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("HERMES_KANBAN_HOME", root)
			t.Setenv("HERMES_KANBAN_WORKSPACES_ROOT", "")
			t.Setenv("HERMES_KANBAN_ATTACHMENTS_ROOT", "")
			t.Setenv("HERMES_KANBAN_BOARD", "")
			db, _, err := OpenRW("default")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			profile := "builder"
			id, err := CreateTask(db, CreateOpts{Title: "write", Assignee: &profile})
			if err != nil {
				t.Fatal(err)
			}
			workspace := filepath.Join(WorkspacesRoot(""), id)
			if err := os.MkdirAll(workspace, 0700); err != nil {
				t.Fatal(err)
			}
			if err := SetWorkspacePath(db, id, workspace); err != nil {
				t.Fatal(err)
			}
			artifact := filepath.Join(workspace, "report.txt")
			if err := os.WriteFile(artifact, []byte("report"), 0600); err != nil {
				t.Fatal(err)
			}
			summary := "wrote report"
			submit := func(paths ...any) (bool, error) {
				meta := map[string]any{"artifacts": paths}
				if action == "complete" {
					return CompleteTask(db, id, CompleteTaskOpts{Summary: &summary, Metadata: meta})
				}
				ok, _, err := RequestReview(db, id, RequestReviewOpts{Summary: &summary, Metadata: meta})
				return ok, err
			}
			var unavailable ArtifactError
			if ok, err := submit(artifact, filepath.Join(workspace, "missing")); ok || !errors.As(err, &unavailable) {
				t.Fatalf("missing file: %v %v", ok, err)
			}
			if task, _ := GetTask(db, id); task.Status != "ready" {
				t.Fatalf("status %s", task.Status)
			}
			if entries, _ := os.ReadDir(TaskAttachmentsDir(id, "")); len(entries) != 0 {
				t.Fatal("files leaked")
			}
			if items, err := ListAttachments(db, id); err != nil || len(items) != 0 {
				t.Fatal("rows leaked", err)
			}
			if action == "complete" {
				var missing UnverifiedCards
				if ok, err := CompleteTask(db, id, CompleteTaskOpts{Summary: &summary, CreatedCards: []string{"missing"}}); ok || !errors.As(err, &missing) {
					t.Fatal("unverified child", ok, err)
				}
			}
			if ok, err := submit(artifact); !ok || err != nil {
				t.Fatal(ok, err)
			}
			items, err := ListAttachments(db, id)
			if err != nil || len(items) != 1 || items[0].Filename != "report.txt" {
				t.Fatalf("%v %v", items, err)
			}
			b, err := os.ReadFile(items[0].StoredPath)
			if err != nil || string(b) != "report" {
				t.Fatalf("contents: %s %v", b, err)
			}
			if action == "complete" {
				if _, err := os.Stat(artifact); !os.IsNotExist(err) {
					t.Fatal("scratch workspace left behind")
				}
			}
		})
	}
}

func TestAttachmentDirectoryContainment(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_KANBAN_HOME", root)
	db, _, err := OpenRW("default")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	id, err := CreateTask(db, CreateOpts{Title: "attachments"})
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	target := filepath.Join(root, "attachments")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, id)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{id, "..", "../etc", ".", "/tmp/path"} {
		if _, err := StoreBoardAttachment(db, target, bad, "data.txt", []byte("test"), nil, nil); err == nil {
			t.Fatal("unsafe attachment write", bad)
		}
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
}
