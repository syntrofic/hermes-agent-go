package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

var quickNames = strings.Fields("state.db config.yaml .env auth.json cron/jobs.json cron/executions.db gateway_state.json channel_directory.json channel_aliases.json processes.json gateway/discord_message_recovery.db projects.db response_store.db memory_store.db verification_evidence.db kanban.db kanban/boards pairing platforms/pairing feishu_comment_pairing.json")

// safePath rejects links in every component, including the final destination.
func safePath(root, rel string) (string, error) {
	if !fs.ValidPath(rel) || rel == "." || strings.ContainsAny(rel, "\\:\x00") {
		return "", errors.New("path traversal blocked")
	}
	path := root
	for _, component := range strings.Split(rel, "/") {
		path = filepath.Join(path, component)
		st, e := os.Lstat(path)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if st.Mode()&os.ModeSymlink != 0 || (!st.Mode().IsRegular() && !st.IsDir()) {
			return "", errors.New("path traversal blocked")
		}
	}
	return path, nil
}

func writePrivate(path string, r io.Reader) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = io.Copy(f, r)
	if e == nil {
		e = f.Sync()
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		os.Remove(path)
	}
	return e
}

func zeroed(path string) bool {
	f, err := openRegular(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 100)
	n, err := f.Read(b)
	return (err == nil || err == io.EOF) && bytes.Equal(b[:n], make([]byte, n))
}

func snapshotEntry(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	if strings.HasSuffix(src, ".db") {
		if err := store.SnapshotDatabase(src, dst); err != nil {
			os.Remove(dst)
			return err
		}
		f, e := openRegular(dst)
		if e != nil {
			return e
		}
		defer f.Close()
		return f.Sync()
	}
	f, e := openRegular(src)
	if e != nil {
		return e
	}
	defer f.Close()
	return writePrivate(dst, f)
}

// CreateQuick atomically publishes a private, WAL-consistent snapshot and its manifest.
func (o Options) CreateQuick(keep int, maxSize int64) (string, error) {
	if strings.ContainsAny(o.Label, "/\\:\x00\r\n") || strings.HasSuffix(o.Label, ".partial") {
		return "", errors.New("invalid snapshot label")
	}
	if err := os.MkdirAll(o.Home, 0700); err != nil {
		return "", err
	}
	lock, err := backupLock(o.Home)
	if err != nil {
		return "", err
	}
	defer lock.Close()
	root, err := safePath(o.Home, QuickSnapshotsDir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	if err = os.Chmod(root, 0700); err != nil {
		return "", err
	}
	ts := time.Now().UTC().Format("20060102-150405")
	base := ts
	var label any
	if o.Label != "" {
		base += "-" + o.Label
		label = o.Label
	}
	id := base
	for i := 2; ; i++ {
		if _, e := os.Lstat(filepath.Join(root, id)); os.IsNotExist(e) {
			break
		} else if e != nil {
			return "", e
		}
		id = fmt.Sprintf("%s-%d", base, i)
	}
	stage, err := os.MkdirTemp(root, "."+id+".*.partial")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	files := map[string]int64{}
	failed, oversized := []string{}, []string{}
	var total int64
	incomplete := false
	for _, name := range quickNames {
		path, err := safePath(o.Home, name)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		}
		err = filepath.WalkDir(path, func(src string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if in(d.Name(), "workspaces attachments") {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() || journal(src) {
				return nil
			}
			rel, e := filepath.Rel(o.Home, src)
			if e != nil {
				return e
			}
			rel = filepath.ToSlash(rel)
			st, e := d.Info()
			if e != nil {
				return e
			}
			if maxSize > 0 && st.Size() > maxSize {
				fmt.Fprintf(o.Out, "  ⚠ Snapshot: skipping %s (%s exceeds %s limit)\n", rel, sizeString(st.Size()), sizeString(maxSize))
				if strings.HasSuffix(rel, ".db") {
					oversized = append(oversized, rel)
				}
				return nil
			}
			dst := filepath.Join(stage, rel)
			if e := snapshotEntry(src, dst); e != nil {
				incomplete = true
				if strings.HasSuffix(rel, ".db") {
					failed = append(failed, rel)
					fmt.Fprintf(o.Out, "  ⚠ Snapshot: SQLite safe copy FAILED for %s — file may be locked or corrupted\n", rel)
					if zeroed(src) {
						extra := ""
						if name != rel {
							extra = " of NULs?"
						}
						fmt.Fprintf(o.Out, "  ⚠ Snapshot: %s looks ZEROED (no SQLite header; %d bytes%s)\n", rel, st.Size(), extra)
					}
				} else {
					fmt.Fprintf(o.Out, "  ⚠ Snapshot: could not copy %s: %v\n", rel, e)
				}
				return nil
			}
			st, e = os.Stat(dst)
			if e != nil {
				return e
			}
			files[rel] = st.Size()
			total += st.Size()
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	if len(failed) > 0 {
		fmt.Fprintf(o.Out, "  ⚠ CRITICAL: could not snapshot DB file(s): %s\n  ⚠ If sessions disappear after the update, check %s. %s\n", strings.Join(failed, ", "), root, recoveryHint)
	}
	if len(files) == 0 {
		if len(failed) > 0 {
			fmt.Fprintf(o.Out, "  ⚠ Snapshot aborted: no files captured (failed DBs: %s)\n", strings.Join(failed, ", "))
		}
		return "", nil
	}
	meta := map[string]any{"id": id, "timestamp": ts, "label": label, "file_count": len(files), "total_size": total, "files": files, "failed_dbs": failed, "oversized_skipped": oversized}
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return "", err
	}
	if err = writePrivate(filepath.Join(stage, "manifest.json"), bytes.NewReader(data)); err != nil {
		return "", err
	}
	err = filepath.WalkDir(stage, func(p string, d fs.DirEntry, e error) error {
		if e == nil && d.IsDir() {
			return syncDir(p)
		}
		return e
	})
	if err == nil {
		err = os.Rename(stage, filepath.Join(root, id))
	}
	if err == nil {
		err = syncDir(root)
	}
	if err != nil {
		return "", err
	}
	if !incomplete && len(oversized) == 0 && keep > 0 {
		pruneQuick(o.Home, keep, id)
	}
	return id, nil
}

func pruneQuick(home string, keep int, pin string) int {
	root, err := safePath(home, QuickSnapshotsDir)
	if err != nil || keep < 0 {
		return 0
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	count, removed := 0, 0
	if pin != "" {
		count++
	}
	for i := len(dirs) - 1; i >= 0; i-- {
		d := dirs[i]
		name := d.Name()
		if name == pin || !d.IsDir() || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".partial") {
			continue
		}
		// Only directories with a real snapshot manifest qualify for retention.
		if _, ok := readManifest(filepath.Join(root, name), name); !ok {
			continue
		}
		count++
		if count > keep && os.RemoveAll(filepath.Join(root, name)) == nil {
			removed++
		}
	}
	return removed
}

func (o Options) Quick() int {
	id, err := o.CreateQuick(20, 0)
	if err != nil {
		return printLockError(o.Out, err)
	}
	if id == "" {
		fmt.Fprintln(o.Out, "No state files found to snapshot.")
		return 0
	}
	fmt.Fprintf(o.Out, "State snapshot created: %s\n  %d snapshot(s) stored in %s/state-snapshots/\n  Restore with: /backup snapshot restore %s\n", id, len(ListQuickSnapshots(o.Home, 20)), o.Display, id)
	return 0
}
