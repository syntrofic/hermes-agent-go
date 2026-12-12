package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
	"github.com/syntrofic/hermes-agent-go/internal/webhook"
)

var migrationURLUser = regexp.MustCompile(`(\b[A-Za-z][A-Za-z0-9+.-]*://)[^/?#\s]*@`)

func (s *Server) migrationScrub(root string) func(string) string {
	secrets := []string{s.token}
	for _, pair := range os.Environ() {
		k, v, _ := strings.Cut(pair, "=")
		if strings.HasPrefix(k, "HERMES_DASHBOARD_") && len(v) >= 4 {
			secrets = append(secrets, v)
		}
	}
	path := filepath.Join(root, ".env")
	if dashboardFileAllowed(path) {
		for k, v := range dotenv.ParseFile(path) {
			if strings.HasPrefix(k, "HERMES_DASHBOARD_") && len(v) >= 4 {
				secrets = append(secrets, v)
			}
		}
	}
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	return func(text string) string {
		for _, secret := range secrets {
			if secret != "" {
				text = strings.ReplaceAll(text, secret, "***")
			}
		}
		return migrationURLUser.ReplaceAllString(text, "${1}***@")
	}
}

func dashboardReadRecord(path string) map[string]any {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil
	}
	b, err := os.ReadFile(path)
	var doc map[string]any
	if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(string(b), "\ufeff")), &doc) != nil {
		return nil
	}
	return doc
}
func dashboardMigrationLog(root string, clean func(string) string) []string {
	lines := []string{}
	dir := filepath.Join(root, "logs")
	path := filepath.Join(dir, "backend-migration.log")
	if st, err := os.Lstat(dir); err != nil || !st.IsDir() || !dashboardFileAllowed(path) {
		return lines
	}
	f, err := os.Open(path)
	if err != nil {
		return lines
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return lines
	}
	const limit = 256 << 10
	if st.Size() > limit {
		if _, err = f.Seek(-limit, io.SeekEnd); err != nil {
			return lines
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil || len(data) == 0 {
		return lines
	}
	text := strings.TrimSuffix(strings.ToValidUTF8(string(data), "�"), "\n")
	if st.Size() > limit {
		_, text, _ = strings.Cut(text, "\n")
	}
	split := strings.Split(text, "\n")
	for _, line := range split[max(0, len(split)-40):] {
		lines = append(lines, clean(strings.TrimSuffix(line, "\r")))
	}
	return lines
}

func dashboardMigrationRun(root string, clean func(string) string) map[string]any {
	result := map[string]any{"state": "none", "step": "", "steps": []map[string]string{}, "message": "", "old_address": "", "new_address": "", "started_at": float64(0), "finished_at": nil, "manual_steps": []string{}, "reason": nil}
	path := filepath.Join(root, "backend_migration.json")
	m := dashboardReadRecord(path)
	field := func(doc map[string]any, k string) string { v, _ := doc[k].(string); return clean(v) }
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		state := field(m, "state")
		problem := ""
		switch {
		case m == nil:
			problem = "exists but cannot be read as a migration record"
		case !slices.Contains([]string{"running", "failed", "done", "rolled_back", "restored"}, state):
			problem = "has an unrecognized migration state"
		default:
			var missing []string
			for _, key := range []string{"state", "steps", "old_backend", "gateway", "backups", "dial"} {
				if _, ok := m[key]; !ok {
					missing = append(missing, key)
				}
			}
			if len(missing) > 0 {
				problem = "is missing " + strings.Join(missing, ", ")
			}
		}
		if problem != "" {
			result["state"] = "failed"
			result["message"] = clean(path + " " + problem + "; nothing can be undone automatically")
			return result
		}
		for _, key := range []string{"state", "step", "message", "old_address", "new_address"} {
			result[key] = field(m, key)
		}
		for _, key := range []string{"started_at", "finished_at"} {
			if n, ok := m[key].(float64); ok {
				result[key] = n
			}
		}
		steps := []map[string]string{}
		rows, _ := m["steps"].([]any)
		for _, raw := range rows {
			if row, ok := raw.(map[string]any); ok {
				steps = append(steps, map[string]string{"name": field(row, "name"), "state": field(row, "state")})
			}
		}
		result["steps"] = steps
		msg := field(m, "message")
		if state == "running" {
			pid, _ := m["pid"].(float64)
			start, _ := m["pid_start_time"].(float64)
			alive := false
			if pid > 0 && start > 0 {
				stamp, err := proc.ProcessStartTime(int(pid))
				alive = err == nil && stamp == uint64(start) && !proc.IsZombie(int(pid))
			}
			result["alive"] = alive
			if !alive {
				if msg != "" {
					msg += "; "
				}
				result["message"] = msg + "interrupted: the next run rolls it back"
			}
			return result
		}
		if state == "rolled_back" || state == "failed" {
			for _, marker := range []string{"; rolled back", "; rollback incomplete"} {
				msg, _, _ = strings.Cut(msg, marker)
			}
			if reason := strings.TrimSpace(msg); reason != "" {
				result["reason"] = reason
			}
		}
	}
	dir := filepath.Join(root, "backend_migration")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return result
	}
	refused := dashboardReadRecord(filepath.Join(dir, "detached-refused.json"))
	at, ok := refused["at"].(float64)
	newest, _ := result["finished_at"].(float64)
	if newest == 0 {
		newest, _ = result["started_at"].(float64)
	}
	if !ok || newest > at {
		return result
	}
	action := "migration"
	if refused["mode"] == "restore" {
		action = "restore"
	}
	code, _ := refused["exit_code"].(float64)
	steps := []string{}
	if items, ok := refused["manual_steps"].([]any); ok {
		for _, v := range items {
			if step, ok := v.(string); ok {
				steps = append(steps, clean(step))
			}
		}
	}
	return map[string]any{"state": "failed", "step": "preflight", "steps": []map[string]string{{"name": "preflight", "state": "failed"}},
		"message":     fmt.Sprintf("the background %s did not start (exit %d): %s; nothing changed", action, int(code), field(refused, "reason")),
		"old_address": field(refused, "old_address"), "new_address": field(refused, "new_address"), "started_at": at, "finished_at": at, "manual_steps": steps, "refused": true, "reason": nil}
}

func (s *Server) handleBackendMigrationStatus(w http.ResponseWriter, r *http.Request) {
	if !s.requireToken(w, r) {
		return
	}
	requested := strings.TrimSpace(r.URL.Query().Get("profile"))
	scope, _, errBody := resolveDashboardProfile(requested, false)
	if requested == "default" {
		scope = dashboardScope{Name: "default", Home: home.DefaultRoot()}
		errBody = nil
	}
	if errBody != nil {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "unknown_profile", "message": "This server has no profile named '" + requested + "'."})
		return
	}
	clean := s.migrationScrub(scope.Home)
	result := dashboardMigrationRun(scope.Home, clean)
	result["log_tail"] = dashboardMigrationLog(scope.Home, clean)
	result["launcher"] = nil
	result["served_by"] = "dashboard"
	result["now"] = float64(time.Now().UnixMicro()) / 1e6
	result["profile"] = scope.Name
	prefix := "hermes -p " + webhook.ShlexQuote(scope.Name)
	root := home.DefaultRoot()
	if filepath.Clean(root) != filepath.Join(os.Getenv("HOME"), ".hermes"+os.Getenv("HERMES_DATA_DIR_SUFFIX")) {
		prefix = "HERMES_HOME=" + webhook.ShlexQuote(root) + " " + prefix
	}
	result["commands"] = map[string]string{"status": prefix + " gateway migrate --backends --status", "restore": prefix + " gateway migrate --backends --restore", "webapp": prefix + " webapp"}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}
