package store

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func ConfiguredJournalMode() string {
	if cfg, err := config.Load(home.ConfigPath()); err == nil {
		if v, ok := config.GetNested(cfg, []string{"database", "journal_mode"}); ok {
			if mode, _ := v.(string); strings.EqualFold(strings.TrimSpace(mode), "delete") {
				return "delete"
			}
		}
	}
	return "wal"
}

// An existing WAL is never switched to DELETE by an ordinary store opener.
// A downgrade requires the separate offline pass and a verified header.
func openJournal(db *sql.DB, path string) error {
	if ConfiguredJournalMode() == "delete" || crossVMFS(path) {
		return nil
	}
	_, err := db.Exec("PRAGMA journal_mode=WAL")
	return err
}

func journalHeader(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var head [20]byte
	_, err = io.ReadFull(f, head[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	if err != nil || string(head[:16]) != "SQLite format 3\x00" {
		return "not-a-database", nil
	}
	switch {
	case head[18] == 1 && head[19] == 1:
		return "delete", nil
	case head[18] == 2 && head[19] == 2:
		return "wal", nil
	default:
		return fmt.Sprintf("unknown(%d/%d)", head[18], head[19]), nil
	}
}

type dbHolder struct {
	pid        int
	name, path string
}

func (h dbHolder) description() string {
	if h.pid <= 0 {
		return "scan"
	}
	return fmt.Sprintf("%s (pid %d)", h.name, h.pid)
}

// Scan the resolved inode family. Unknown results block offline maintenance
// by default. A force flag for a journal flip cannot waive a known opener.
func dbHolders(path string) []dbHolder {
	unknown := func(err error) []dbHolder { return []dbHolder{{-1, "scan", err.Error()}} }
	path, err := filepath.Abs(path)
	if err == nil {
		path, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return unknown(err)
	}
	var files []string
	var stats []os.FileInfo
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		file := path + suffix
		st, err := os.Stat(file)
		if err != nil {
			if suffix != "" && os.IsNotExist(err) {
				continue
			}
			return unknown(err)
		}
		files = append(files, file)
		stats = append(stats, st)
	}
	var holders []dbHolder
	if runtime.GOOS == "linux" {
		processes, err := os.ReadDir("/proc")
		if err != nil {
			return unknown(err)
		}
		for _, process := range processes {
			pid, err := strconv.Atoi(process.Name())
			if err != nil || pid == os.Getpid() {
				continue
			}
			proc := "/proc/" + process.Name() + "/"
			fds, err := os.ReadDir(proc + "fd")
			if err != nil {
				if os.IsPermission(err) {
					name, _ := os.ReadFile(proc + "comm")
					if strings.Contains(strings.ToLower(string(name)), "hermes") {
						holders = append(holders, dbHolder{pid, strings.TrimSpace(string(name)), "uninspectable holder"})
					}
				}
				continue
			}
			for _, fd := range fds {
				p := proc + "fd/" + fd.Name()
				target, err := os.Readlink(p)
				if err != nil || !filepath.IsAbs(target) {
					continue
				}
				st, _ := os.Stat(p)
				for i, file := range files {
					if file == strings.TrimSuffix(target, " (deleted)") || st != nil && os.SameFile(stats[i], st) {
						name, _ := os.ReadFile(proc + "comm")
						holders = append(holders, dbHolder{pid, strings.TrimSpace(string(name)), target})
						break
					}
				}
			}
		}
		return holders
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	binary := "lsof"
	if runtime.GOOS == "darwin" {
		binary = "/usr/sbin/lsof"
	}
	cmd := exec.CommandContext(ctx, binary, append([]string{"-nP", "-Fpcn", "--"}, files...)...)
	data, err := cmd.Output()
	if err != nil {
		x, ok := err.(*exec.ExitError)
		if !ok || x.ExitCode() != 1 || len(x.Stderr) != 0 || len(data) != 0 {
			return unknown(err)
		}
		return nil
	}
	var name string
	var pid int
	for _, line := range strings.Split(string(data), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			name = ""
		case 'c':
			name = line[1:]
		case 'n':
			if pid != os.Getpid() {
				holders = append(holders, dbHolder{pid, name, line[1:]})
			}
		}
	}
	return holders
}

func MaintenanceRefusal(path, command string) string {
	holders := dbHolders(path)
	if len(holders) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Refusing `hermes sessions %s`: another process is using %s.\n", command, path)
	for _, h := range holders {
		if h.pid > 0 {
			fmt.Fprintf(&out, "  %s: %s\n", h.description(), filepath.Base(h.path))
		} else {
			fmt.Fprintf(&out, "  cannot prove the database is quiet (holder scan incomplete: %.120s)\n", h.path)
		}
	}
	out.WriteString("Rewriting the database under a live writer is how every agent ends up refusing turns with the retired state.db-wal error. Nothing is lost.\n")
	out.WriteString("Stop them first (`hermes gateway stop`, quit the Desktop app, pause cron), then re-run.\nOverride with --force if you accept the risk.\nRecovery guide: https://hermes-agent.nousresearch.com/docs/user-guide/session-storage-recovery")
	return out.String()
}

func unsafeWALVersion(version string) bool {
	var major, minor, patch int
	if n, _ := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); n != 3 {
		return true
	}
	v := major*1000000 + minor*1000 + patch
	return v >= 3007000 && v < 3051003 && !(minor == 50 && patch >= 7) && !(minor == 44 && patch >= 6)
}

func offlineSQLite(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=rw"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA busy_timeout=0"); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func SetJournalMode(path, mode string, force bool) (string, error) {
	if mode != "wal" && mode != "delete" {
		return "", fmt.Errorf("invalid journal mode: %s", mode)
	}
	before, err := journalHeader(path)
	if err != nil {
		return "", fmt.Errorf("Cannot read %s: %w", path, err)
	}
	if before == mode {
		return before, nil
	}
	if before != "wal" && before != "delete" {
		return "", fmt.Errorf("Refusing to change the journal mode of %s: its file header reads %s, so it is not a Hermes SQLite store this command can convert (pass --db PATH to point at one).", path, before)
	}
	if mode == "wal" && crossVMFS(path) {
		return "", fmt.Errorf("Refusing to change the journal mode of %s: WAL shared memory silently corrupts on cross-VM filesystems (virtiofs/9p — Docker Desktop, OrbStack, Lima bind mounts). Keep this store on journal_mode=delete or move it to a native filesystem.", path)
	}
	var refusal strings.Builder
	for _, h := range dbHolders(path) {
		if force && h.pid <= 0 {
			continue
		}
		if refusal.Len() == 0 {
			fmt.Fprintf(&refusal, "Refusing to change the journal mode of %s: other processes hold it open (a live switch would destroy their uncheckpointed commits). Stop them and re-run:", path)
		}
		fmt.Fprintf(&refusal, "\n    pid %d — %s: %s", h.pid, h.description(), h.path)
	}
	if refusal.Len() > 0 {
		return "", fmt.Errorf("%s", refusal.String())
	}
	db, err := offlineSQLite(path)
	if err != nil {
		return "", fmt.Errorf("Cannot open %s: %w", path, err)
	}
	if mode == "wal" {
		var version string
		if err = db.QueryRow("SELECT sqlite_version()").Scan(&version); err != nil {
			db.Close()
			return "", err
		}
		if unsafeWALVersion(version) {
			db.Close()
			return "", fmt.Errorf("Refusing to enable WAL: the linked SQLite %s has the WAL-reset bug (https://sqlite.org/wal.html#walresetbug). Upgrade to 3.51.3+ first.", version)
		}
	}
	var reported string
	err = db.QueryRow("PRAGMA journal_mode=" + mode).Scan(&reported)
	closeErr := db.Close()
	if err != nil {
		return "", fmt.Errorf("journal_mode=%s refused: %w (another opener appeared; nothing was changed)", strings.ToUpper(mode), err)
	}
	if closeErr != nil {
		return "", closeErr
	}
	after, err := journalHeader(path)
	if err != nil {
		return "", fmt.Errorf("Cannot re-read %s after the switch: %w", path, err)
	}
	if after != mode {
		return "", fmt.Errorf("SQLite reported journal_mode=%s but the file header reads %s; not converted.", reported, after)
	}
	return before, nil
}
