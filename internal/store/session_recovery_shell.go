package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const noRecoveryShell = "A last-resort page-level salvage is available when a `.recover`-capable `sqlite3` command-line shell is installed: its `.recover` command can rebuild rows into lost_and_found tables even when the table schemas are unreadable (this is a CLI-only feature, not part of Python's sqlite3 module, and some distro builds lack it — the shell must include the sqlite_dbpage extension, as the official builds from sqlite.org do). Install such a sqlite3 CLI (e.g. `brew install sqlite` or the precompiled sqlite-tools from sqlite.org) so it is on PATH, then re-run with --allow-partial."
const unsafeRecoveryShell = "salvage against a Hermes database with the WAL-reset bug (https://sqlite.org/wal.html#walresetbug, fixed in 3.51.3+ / backports 3.50.7 / 3.44.6; the vulnerable fresh-opener can unlink a live WAL/SHM pair and split the database into two generations, losing acknowledged writes — #100368). Install a fixed sqlite3 CLI (3.51.3+, e.g. `brew install sqlite` or the precompiled sqlite-tools from sqlite.org)"

func safeRecoveryVersion(version string) bool {
	var major, minor, patch int
	if n, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil || n != 3 {
		return false
	}
	return major > 3 || major == 3 && (minor > 51 || minor == 51 && patch >= 3 || minor == 50 && patch >= 7 || minor == 44 && patch >= 6)
}

func recoveryShell(dir, missing string) (string, error) {
	unavailable := fmt.Errorf("Partial recovery still requires readable table schemas for: %s. %s", missing, noRecoveryShell)
	binary, err := exec.LookPath("sqlite3")
	if err != nil || !filepath.IsAbs(binary) {
		return "", unavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	probe := filepath.Join(dir, "probe.db")
	db, err := sql.Open("sqlite", probe)
	if err != nil {
		return "", err
	}
	_, err = db.Exec("CREATE TABLE t(x); INSERT INTO t VALUES(1)")
	db.Close()
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, binary, "-batch", "-init", os.DevNull, "-readonly", probe, ".recover")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	output, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(output), "sqlite_dbpage") {
		return "", unavailable
	}
	data, err := exec.CommandContext(ctx, binary, "--version").Output()
	fields := strings.Fields(string(data))
	if err != nil || len(fields) == 0 {
		return "", unavailable
	}
	if !safeRecoveryVersion(fields[0]) {
		return "", fmt.Errorf("Partial recovery requires a page-level salvage shell, but the only sqlite3 CLI on PATH is not safe to use for it: it reports version %s, which has %s. The readable table schemas for: %s are still required.", fields[0], unsafeRecoveryShell, missing)
	}
	return binary, nil
}

type recoveryTail []byte

func (p *recoveryTail) Write(data []byte) (int, error) {
	n := len(data)
	if len(data) > 8192 {
		data = data[len(data)-8192:]
	}
	*p = append(*p, data...)
	if len(*p) > 8192 {
		*p = (*p)[len(*p)-8192:]
	}
	return n, nil
}
func (p recoveryTail) String() string {
	runes := []rune(string(p))
	return string(runes[max(0, len(runes)-2000):])
}

func usablePageDB(path string) bool {
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return false
	}
	db, err := offlineSQLite(path)
	if err != nil {
		return false
	}
	defer db.Close()
	var n int
	return db.QueryRow("SELECT 1 FROM sqlite_master WHERE type='table' LIMIT 1").Scan(&n) == nil
}

// recoverPageDump runs only on private copies. Loading stays in SQLite safe
// mode, with no user initialization file and no inherited secrets. The
// resulting file is untrusted input to a second, schema-aware copy.
func recoverPageDump(binary, src, dest, operation string) (recoveryFields, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	dir := filepath.Dir(src)
	dump := exec.CommandContext(ctx, binary, "-batch", "-init", os.DevNull, "-readonly", src, operation)
	load := exec.CommandContext(ctx, binary, "-batch", "-init", os.DevNull, "-safe", dest)
	for _, cmd := range []*exec.Cmd{dump, load} {
		cmd.Dir = dir
		cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	}
	var dumpErr, loadErr recoveryTail
	dump.Stderr, load.Stderr = &dumpErr, &loadErr
	pipe, err := dump.StdoutPipe()
	if err != nil {
		return nil, err
	}
	defer pipe.Close()
	load.Stdin = pipe
	if err = dump.Start(); err != nil {
		return nil, err
	}
	if err = load.Start(); err != nil {
		cancel()
		_ = dump.Wait()
		return nil, err
	}
	pipe.Close()
	_ = load.Wait()
	_ = dump.Wait()
	if ctx.Err() != nil {
		return nil, errors.New("sqlite3 .recover timed out after 3600s")
	}
	return recoveryFields{"command": operation, "dump_returncode": dump.ProcessState.ExitCode(), "load_returncode": load.ProcessState.ExitCode(),
		"dump_stderr_tail": dumpErr.String(), "load_stderr_tail": loadErr.String(), "usable": usablePageDB(dest)}, nil
}

func recoverPageFile(src string, missing []string) (*sql.DB, recoveryFields, error) {
	dir := filepath.Dir(src)
	binary, err := recoveryShell(dir, strings.Join(missing, ", "))
	if err != nil {
		return nil, nil, err
	}
	reports := []recoveryFields{}
	note := recoveryFields{"binary": binary}
	for pass := 0; pass < 2; pass++ {
		badHeader := false
		for _, operation := range []string{".recover --ignore-freelist", ".recover"} {
			path := filepath.Join(dir, fmt.Sprintf("lost-%d.db", len(reports)))
			report, err := recoverPageDump(binary, src, path, operation)
			if err != nil {
				return nil, nil, err
			}
			reports = append(reports, report)
			if report["usable"] == true {
				note["attempts"] = reports
				db, err := offlineSQLite(path)
				if err != nil {
					return nil, nil, err
				}
				if _, err = db.Exec("PRAGMA trusted_schema=OFF; PRAGMA query_only=ON"); err != nil {
					db.Close()
					return nil, nil, err
				}
				return db, note, nil
			}
			if strings.Contains(report["dump_stderr_tail"].(string), "not a database") {
				badHeader = true
			}
		}
		if !badHeader || pass == 1 {
			break
		}
		// A damaged magic header prevents the shell from probing page sizes.
		// Clear only the scratch copy's header for the last-resort attempt.
		file, err := os.OpenFile(src, os.O_WRONLY, 0)
		if err != nil {
			return nil, nil, err
		}
		_, err = file.WriteAt(make([]byte, 100), 0)
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		note["header_zeroed"] = true
	}
	var details []string
	for _, r := range reports {
		msg := r["dump_stderr_tail"].(string)
		if msg == "" {
			msg = r["load_stderr_tail"].(string)
		}
		details = append(details, strings.TrimSpace(fmt.Sprintf("[%s] dump rc=%v load rc=%v %s", r["command"], r["dump_returncode"], r["load_returncode"], msg)))
	}
	return nil, nil, fmt.Errorf("Partial recovery could not read the table schemas for: %s, and page-level .recover salvage failed: sqlite3 .recover did not produce a usable lost_and_found database: %s", strings.Join(missing, ", "), strings.Join(details, "; "))
}
