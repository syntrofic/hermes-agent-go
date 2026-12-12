package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func backupReadOnly(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	for _, suffix := range recoverySuffixes {
		st, err := os.Lstat(abs + suffix)
		if suffix != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, errors.New("refusing a linked or non-regular database")
		}
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA busy_timeout=3000; PRAGMA query_only=ON; PRAGMA trusted_schema=OFF"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func CheckBackupDatabase(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Size() < 100 || !st.Mode().IsRegular() {
		return errors.New("invalid SQLite file")
	}
	db, err := backupReadOnly(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if st.Size() > 2<<30 {
		var count int
		return db.QueryRow("SELECT count(*) FROM sqlite_master").Scan(&count)
	}
	var check string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil {
		return err
	}
	if check != "ok" {
		return errors.New("SQLite integrity check failed")
	}
	return nil
}

// SnapshotDatabase uses SQLite's page API to include committed WAL content.
func SnapshotDatabase(source, target string) error {
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		return errors.New("snapshot target already exists")
	}
	db, err := backupReadOnly(source)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = sqliteTransfer(db, target, false); err != nil {
		return err
	}
	if err = os.Chmod(target, 0600); err != nil {
		return err
	}
	return CheckBackupDatabase(target)
}

func backupEpoch(path string) (int64, error) {
	db, err := backupReadOnly(path)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var exists bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='runtime_epoch')").Scan(&exists); err != nil || !exists {
		return 0, err
	}
	var epoch int64
	err = db.QueryRow("SELECT epoch FROM runtime_epoch WHERE singleton=1").Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return epoch, err
}

// RestoreDatabase publishes a staged image under an exclusive profile lock.
// Keep the live inode and preserve a monotonic authority epoch across restores.
func RestoreDatabase(staged, target string) error {
	if err := CheckBackupDatabase(staged); err != nil {
		return errors.New("the archived database failed its integrity check; the existing database was left untouched.")
	}
	st, err := os.Lstat(target)
	if os.IsNotExist(err) {
		for _, suffix := range recoverySuffixes[1:] {
			if _, e := os.Lstat(target + suffix); !os.IsNotExist(e) {
				return errors.New("an orphan database journal exists")
			}
		}
		if deletedBackupHolder(target) {
			return fmt.Errorf("%s may still be open by another process; stop it and re-run the import", filepath.Base(target))
		}
		return os.Link(staged, target)
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("refusing a linked or non-regular database")
	}
	for _, suffix := range recoverySuffixes[1:] {
		side, e := os.Lstat(target + suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil || !side.Mode().IsRegular() {
			return errors.New("refusing a linked or non-regular journal")
		}
	}
	if filepath.Base(target) == "state.db" {
		floor, err := backupEpoch(target)
		if err != nil {
			return fmt.Errorf("cannot verify existing runtime epoch, use sessions recover: %w", err)
		}
		source, err := backupEpoch(staged)
		if err != nil {
			return err
		}
		if floor > source {
			db, err := offlineSQLite(staged)
			if err != nil {
				return err
			}
			_, err = db.Exec(`PRAGMA trusted_schema=OFF; CREATE TABLE IF NOT EXISTS runtime_epoch(
                singleton INTEGER PRIMARY KEY CHECK (singleton=1),epoch INTEGER NOT NULL CHECK (epoch>0),instance_id TEXT NOT NULL)`)
			if err == nil {
				_, err = db.Exec(`INSERT INTO runtime_epoch VALUES(1,?,'offline-restore')
                    ON CONFLICT(singleton) DO UPDATE SET epoch=excluded.epoch,instance_id=excluded.instance_id`, floor)
			}
			db.Close()
			if err != nil {
				return err
			}
		}
	}
	live, err := offlineSQLite(target)
	if err != nil {
		return err
	}
	defer live.Close()
	if err := sqliteTransfer(live, staged, true); err != nil {
		return fmt.Errorf("live-safe restore refused or failed: %w", err)
	}
	return nil
}

func deletedBackupHolder(target string) bool {
	parent, err := filepath.EvalSymlinks(filepath.Dir(target))
	if err != nil {
		return true
	}
	target = filepath.Join(parent, filepath.Base(target))
	if runtime.GOOS == "linux" {
		links, _ := filepath.Glob("/proc/[0-9]*/fd/*")
		for _, link := range links {
			path, err := os.Readlink(link)
			if err == nil && path == target+" (deleted)" {
				return true
			}
		}
	} else if runtime.GOOS == "darwin" {
		raw, _ := exec.Command("/usr/sbin/lsof", "-nP", "+L1", "-Fn").Output()
		for _, line := range strings.Split(string(raw), "\n") {
			if line == "n"+target || line == "n"+target+" (deleted)" {
				return true
			}
		}
	}
	return false
}

func BackupRowCounts(path string) (string, int64, int64) {
	db, err := backupReadOnly(path)
	if err != nil {
		return "", 0, 0
	}
	defer db.Close()
	for _, pair := range [][2]string{{"sessions", "messages"}, {"tasks", "events"}} {
		var a, b int64
		if err := db.QueryRow("SELECT (SELECT count(*) FROM "+pair[0]+"),(SELECT count(*) FROM "+pair[1]+")").Scan(&a, &b); err == nil {
			return pair[0], a, b
		}
	}
	return "", 0, 0
}
