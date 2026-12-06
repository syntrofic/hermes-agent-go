package cli

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official profile_cmd._profile_delete over profiles.delete_profile and profiles_remove.py.
func init() { Register("profile delete", withStartupHome(cmdProfileDelete)) }

func cmdProfileDelete(c *Ctx) int {
	if err := deleteProfile(c, strArg(c, "profile_name"), boolArg(c, "yes")); err != nil {
		fmt.Fprintf(c.Stdout, "Error: %s\n", err)
		return 1
	}
	return 0
}

// printDeleteSummary is profiles._print_delete_summary.
func printDeleteSummary(w io.Writer, canon, dir string, gwRunning bool, wrapper string) {
	model, provider := readConfigModel(dir)
	skills := countSkills(dir)
	dn, dv, ds := readDistributionMeta(dir)
	fmt.Fprintf(w, "\nProfile: %s\n", canon)
	fmt.Fprintf(w, "Path:    %s\n", dir)
	if model != "" {
		if provider != "" {
			fmt.Fprintf(w, "Model:   %s (%s)\n", model, provider)
		} else {
			fmt.Fprintf(w, "Model:   %s\n", model)
		}
	}
	if skills != 0 {
		fmt.Fprintf(w, "Skills:  %d\n", skills)
	}
	if dn != "" {
		if dv == "" {
			dv = "?"
		}
		fmt.Fprintf(w, "Distribution: %s@%s\n", dn, dv)
		if ds != "" {
			fmt.Fprintf(w, "Installed from: %s\n", ds)
		}
	}
	fmt.Fprintln(w, "\nThis will permanently delete:")
	fmt.Fprintln(w, "  • All config, API keys, memories, sessions, skills, cron jobs")
	if wrapper != "" {
		fmt.Fprintf(w, "  • Command alias (%s)\n", wrapper)
	}
	if gwRunning {
		fmt.Fprintln(w, "  ⚠ Gateway is running — it will be stopped.")
	}
}

// deleteProfile is profiles.delete_profile.
func deleteProfile(c *Ctx, name string, yes bool) error {
	out := c.Stdout
	canon, err := home.NormalizeProfileName(name)
	if err != nil {
		return err
	}
	if canon == "default" {
		return errors.New("Cannot delete the default profile (~/.hermes).\nTo remove everything, use: hermes uninstall")
	}
	if canon, err = home.CanonValid(canon); err != nil {
		return err
	}
	dir := profileDir(canon)
	if !isDir(dir) {
		return unknownProfileError(canon)
	}
	gwRunning := gateway.ProbeHome(dir).Running
	wrapper := ""
	if w := filepath.Join(wrapperDir(), canon); isOurWrapper(w) {
		wrapper = w
	}
	printDeleteSummary(out, canon, dir, gwRunning, wrapper)
	if !yes {
		fmt.Fprintln(out)
		fmt.Fprintf(out, "Type '%s' to confirm: ", canon)
		line, rerr := bufio.NewReader(c.Stdin).ReadString('\n')
		confirm, ok := strings.TrimSpace(line), true
		if rerr != nil && line == "" {
			ok = false
			fmt.Fprintln(out)
		}
		if !ok || confirm != canon {
			fmt.Fprintln(out, "Cancelled.")
			return nil
		}
	}
	cleanupGatewayService(out, canon, dir)
	if gwRunning {
		stopGatewayProcess(out, dir)
	}
	stopProfileBackends(out, canon, dir)
	markProfileDeleted(dir, true)
	retargetActiveProfile(out, canon, "default", "✓ Active profile reset to default")
	settled := purgeProfileIdentity(c.Stderr, canon, liveDefaultMultiplexer())
	if wrapper != "" && removeWrapperScript(canon) {
		fmt.Fprintf(out, "✓ Removed %s\n", wrapper)
	}
	var removeErr error
	if !waitGatewayLockFree(dir, 60*time.Second) {
		removeErr = errors.New("a running gateway still owns this profile; retry the delete once it settles")
	} else if err := rmtreeWithRetry(dir); err != nil {
		removeErr = err
	} else {
		recordDeleteFinished(out, dir)
		fmt.Fprintf(out, "✓ Removed %s\n", dir)
	}
	if removeErr != nil {
		fmt.Fprintf(out, "⚠ Could not remove %s: %s\n", dir, removeErr)
		msg := fmt.Sprintf("Could not remove profile directory %s: %s", dir, removeErr)
		if left := deleteIncompleteMessage(canon, dir); left != "" {
			msg += ". " + left
		}
		return errors.New(msg)
	}
	fmt.Fprintf(out, "\nProfile '%s' deleted.\n", canon)
	if !settled {
		return fmt.Errorf("Profile '%s' was deleted, but its session/routing identity settlement is still pending — run: hermes profile purge-identity %s", canon, canon)
	}
	return nil
}

// recordDeleteFinished is profiles_remove.record_delete_finished (rewrite only, never create).
func recordDeleteFinished(out io.Writer, dir string) {
	f, err := os.OpenFile(profileTombstone(dir), os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(out, "⚠ Could not record the delete of %s as finished: %s. If '%s' later lists as delete incomplete, finish it with `hermes profile delete %s`.\n", dir, err, filepath.Base(dir), filepath.Base(dir))
		}
		return
	}
	f.Write([]byte("deleted\n"))
	f.Close()
}

// waitGatewayLockFree is profiles_remove.wait_profile_unowned: true once nobody holds the
// home's gateway.lock flock (a missing lock has no holder).
func waitGatewayLockFree(dir string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		fd, err := syscall.Open(filepath.Join(dir, "gateway.lock"), syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			if errors.Is(err, syscall.ENOENT) {
				return true
			}
		} else {
			lerr := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
			syscall.Close(fd)
			if lerr == nil {
				return true
			}
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// rmtreeWithRetry is profiles_remove._rmtree_with_retry with _rmtree_make_writable.
func rmtreeWithRetry(dir string) error {
	var last error
	for attempt := 0; attempt < 3; attempt++ {
		filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				if st, e := os.Lstat(p); e == nil && st.Mode().Perm()&0o200 == 0 {
					os.Chmod(p, st.Mode().Perm()|0o200)
				}
			}
			return nil
		})
		if err := os.RemoveAll(dir); err == nil {
			return nil
		} else {
			last = err
		}
		if !lexists(dir) {
			return nil
		}
		if attempt < 2 {
			time.Sleep(time.Duration(300*(attempt+1)) * time.Millisecond)
		}
	}
	return last
}

var pythonInterpRe = regexp.MustCompile(`^python[\d.]*w?(\.exe)?$`)

// isHermesArgv is profiles._is_hermes_argv.
func isHermesArgv(argv []string) bool {
	joined := strings.Join(argv, " ")
	exe := strings.ToLower(filepath.Base(argv[0]))
	for _, m := range []string{"hermes_cli.main", "hermes-gateway", "tui_gateway"} {
		if strings.Contains(joined, m) {
			return true
		}
	}
	if strings.HasPrefix(exe, "hermes") {
		return true
	}
	if len(argv) >= 2 && pythonInterpRe.MatchString(exe) {
		script := strings.ToLower(filepath.Base(argv[1]))
		if i := strings.LastIndex(script, "."); i >= 0 {
			script = script[:i]
		}
		return script == "hermes" || script == "hermes-agent" || script == "hermes-acp"
	}
	return false
}

func procArgs(pid int, file string) []string {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/%s", pid, file))
	if err != nil || len(raw) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
}

func procPPID(pid int) int {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(raw)
	i := strings.LastIndex(s, ")")
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 2 {
		return 0
	}
	n, _ := strconv.Atoi(f[1])
	return n
}

// profileBoundBackendPIDs is profiles._profile_bound_backend_pids over /proc.
func profileBoundBackendPIDs(canon, dir string) []int {
	resolved := resolvePath(dir)
	skip := map[int]bool{}
	for p := os.Getpid(); p > 0 && !skip[p]; p = procPPID(p) {
		skip[p] = true
	}
	ents, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	uid := os.Getuid()
	var pids []int
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || skip[pid] {
			continue
		}
		var st syscall.Stat_t
		if syscall.Stat(fmt.Sprintf("/proc/%d", pid), &st) != nil || int(st.Uid) != uid {
			continue
		}
		argv := procArgs(pid, "cmdline")
		if len(argv) == 0 || !isHermesArgv(argv) {
			continue
		}
		backend := false
		for _, tok := range argv {
			switch strings.ToLower(tok) {
			case "serve", "dashboard", "gateway":
				backend = true
			}
		}
		if !backend {
			continue
		}
		bound := false
		for i, tok := range argv {
			sel := ""
			if (tok == "--profile" || tok == "-p") && i+1 < len(argv) {
				sel = argv[i+1]
			} else if strings.HasPrefix(tok, "--profile=") {
				sel = strings.SplitN(tok, "=", 2)[1]
			}
			if sel != "" {
				if n, err := home.NormalizeProfileName(sel); err == nil && n == canon {
					bound = true
				}
			}
		}
		if !bound {
			for _, kv := range procArgs(pid, "environ") {
				if v, ok := strings.CutPrefix(kv, "HERMES_HOME="); ok && v != "" && resolvePath(v) == resolved {
					bound = true
				}
			}
		}
		if bound {
			pids = append(pids, pid)
		}
	}
	return pids
}

// stopProfileBackends is profiles._stop_profile_backends.
func stopProfileBackends(out io.Writer, canon, dir string) {
	pids := profileBoundBackendPIDs(canon, dir)
	if len(pids) == 0 {
		return
	}
	for _, pid := range pids {
		syscall.Kill(pid, syscall.SIGTERM)
	}
	gone := false
	for i := 0; i < 20 && !gone; i++ {
		time.Sleep(500 * time.Millisecond)
		gone = true
		for _, pid := range pids {
			if syscall.Kill(pid, 0) == nil && !procZombie(pid) {
				gone = false
			}
		}
	}
	if !gone {
		for _, pid := range pids {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
	fmt.Fprintf(out, "✓ Stopped %d profile backend process(es)\n", len(pids))
}

func procZombie(pid int) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return true
	}
	i := bytes.LastIndexByte(raw, ')')
	return i >= 0 && i+2 < len(raw) && raw[i+2] == 'Z'
}
