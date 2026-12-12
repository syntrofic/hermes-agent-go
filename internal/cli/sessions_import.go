package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/syntrofic/hermes-agent-go/internal/agent"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

var importWrapper = regexp.MustCompile(`(?i)^<(?:user_instructions|environment_context|recommended_plugins|skills_instructions|permissions[_-]instructions|turn_context|command-name|command-message|local-command-stdout|system-reminder)\b`)
var importLabels = map[string]string{"claude": "Claude Code", "codex": "Codex CLI", "": "Claude Code or Codex CLI"}

type foreignSession struct {
	source, path, cwd, title, foreignID string
	modified                            time.Time
	turns                               []store.ImportedTurn
}

func clipImported(s string, n int) string { v := []rune(s); return string(v[:min(len(v), n)]) }

func importedContent(content any) string {
	if value, ok := content.(string); ok {
		return value
	}
	blocks, _ := content.([]any)
	var texts []string
	for _, block := range blocks {
		text, _ := block.(string)
		obj, _ := block.(map[string]any)
		switch obj["type"] {
		case "text", "input_text", "output_text":
			text = gatewayText(obj["text"])
		case "image":
			text = "[image]"
		case "tool_use":
			name := gatewayText(obj["name"])
			if name == "" {
				name = "tool"
			}
			text = "[ran tool: " + name + "]"
		}
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			texts = append(texts, trimmed)
		}
	}
	return strings.Join(texts, "\n\n")
}

func parseForeignSession(source, path string) foreignSession {
	s := foreignSession{source: source, path: path}
	f, err := os.Open(path)
	if err != nil {
		return s
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil {
		s.modified = st.ModTime()
	}
	in := bufio.NewReader(f)
	var guessed string
	for {
		line, err := in.ReadString('\n')
		if len(line) == 0 && err != nil {
			break
		}
		var obj map[string]any
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))), &obj) != nil {
			continue
		}
		kind := gatewayText(obj["type"])
		var msg map[string]any
		if source == "claude" {
			if kind == "summary" {
				if title := strings.TrimSpace(gatewayText(obj["summary"])); title != "" {
					s.title = title
				}
				continue
			}
			if kind != "user" && kind != "assistant" || obj["isSidechain"] == true || obj["isMeta"] == true {
				continue
			}
			if s.cwd == "" {
				s.cwd = gatewayText(obj["cwd"])
			}
			if s.foreignID == "" {
				s.foreignID = gatewayText(obj["sessionId"])
			}
			msg, _ = obj["message"].(map[string]any)
		} else {
			payload, _ := obj["payload"].(map[string]any)
			if kind == "session_meta" {
				if cwd, ok := payload["cwd"].(string); ok {
					s.cwd = cwd
				}
				if id := gatewayText(payload["session_id"]); id != "" {
					s.foreignID = id
				} else if id, ok := payload["id"].(string); ok {
					s.foreignID = id
				}
				continue
			}
			if kind != "response_item" {
				continue
			}
			switch payload["type"] {
			case "message":
				msg = payload
			case "custom_tool_call", "function_call", "local_shell_call":
				name := gatewayText(payload["name"])
				if name == "" {
					name = gatewayText(payload["tool"])
				}
				if name == "" {
					name = "tool"
				}
				msg = map[string]any{"role": "assistant", "content": "[ran tool: " + name + "]"}
			}
		}
		role := gatewayText(msg["role"])
		if role != "user" && role != "assistant" {
			continue
		}
		text := strings.TrimSpace(importedContent(msg["content"]))
		if text == "" || role == "user" && importWrapper.MatchString(text) {
			continue
		}
		if role == "user" && guessed == "" {
			first, _, _ := strings.Cut(text, "\n")
			guessed = clipImported(strings.TrimSpace(first), 120)
		}
		if len(s.turns) == 0 && role == "assistant" {
			s.turns = append(s.turns, store.ImportedTurn{Role: "user", Content: "(imported conversation begins with an assistant reply)"})
		}
		if n := len(s.turns); n > 0 && s.turns[n-1].Role == role {
			s.turns[n-1].Content += "\n\n" + text
		} else {
			s.turns = append(s.turns, store.ImportedTurn{Role: role, Content: text})
		}
	}
	if s.title == "" {
		s.title = guessed
	}
	if s.title == "" {
		s.title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	}
	return s
}

func foreignSessions(source string) []foreignSession {
	user, _ := os.UserHomeDir()
	var found []foreignSession
	for _, name := range []string{"claude", "codex"} {
		if source != "" && source != name {
			continue
		}
		env, folder, pattern := "CLAUDE_CONFIG_DIR", "projects", "*.jsonl"
		if name == "codex" {
			env, folder, pattern = "CODEX_HOME", "sessions", "rollout-*.jsonl"
		}
		base := strings.TrimSpace(os.Getenv(env))
		if base == "" {
			base = filepath.Join(user, "."+name)
		}
		root, err := filepath.EvalSymlinks(filepath.Join(expandUser(base), folder))
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || path == root {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return nil
			}
			if entry.IsDir() {
				if name == "claude" && filepath.Dir(rel) != "." {
					return filepath.SkipDir
				}
				return nil
			}
			match, _ := filepath.Match(pattern, entry.Name())
			if !match || name == "claude" && filepath.Dir(rel) == "." {
				return nil
			}
			real, err := filepath.EvalSymlinks(path)
			if err != nil {
				return nil
			}
			under, err := filepath.Rel(root, real)
			if err != nil || !filepath.IsLocal(under) {
				return nil
			}
			st, err := os.Stat(real)
			if err != nil || !st.Mode().IsRegular() {
				return nil
			}
			if s := parseForeignSession(name, real); len(s.turns) > 0 {
				found = append(found, s)
			}
			return nil
		})
	}
	slices.SortStableFunc(found, func(a, b foreignSession) int { return b.modified.Compare(a.modified) })
	return found[:min(25, len(found))]
}

func pickForeignSession(c *Ctx, source string) (foreignSession, bool) {
	list := foreignSessions(source)
	var empty foreignSession
	if len(list) == 0 {
		fmt.Fprintf(c.Stdout, "No %s sessions found on this machine.\n", importLabels[source])
		return empty, false
	}
	fmt.Fprintln(c.Stdout, "Foreign sessions (newest first):")
	for i, s := range list {
		ws := ""
		if s.cwd != "" {
			ws = "  (" + browseClean(filepath.Base(s.cwd)) + ")"
		}
		fmt.Fprintf(c.Stdout, "  %2d. %s  [%s] %s%s  [%d turns]\n", i+1, s.modified.Local().Format("2006-01-02 15:04"), importLabels[s.source], browseClean(clipImported(s.title, 60)), ws, len(s.turns))
	}
	if !stdinIsTTY(c.Stdin) {
		fmt.Fprintln(c.Stdout, "Non-interactive terminal — pass the file path directly:\n  hermes sessions import --from claude|codex <path>")
		return empty, false
	}
	fmt.Fprintf(c.Stdout, "Import which session? [1-%d, empty to cancel] ", len(list))
	line, _ := bufio.NewReader(c.Stdin).ReadString('\n')
	text := strings.TrimSpace(line)
	if text == "" {
		return empty, false
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		fmt.Fprintln(c.Stdout, "Not a number:", text)
		return empty, false
	}
	if n < 1 || n > len(list) {
		fmt.Fprintln(c.Stdout, "Out of range:", n)
		return empty, false
	}
	return list[n-1], true
}

func importForeign(s foreignSession) (string, error) {
	if len(s.turns) == 0 {
		return "", fmt.Errorf("No user/assistant conversation turns found in %s", s.path)
	}
	first, _, _ := strings.Cut(s.turns[0].Content, "\n")
	first = strings.TrimSpace(first)
	if len([]rune(first)) > 60 {
		first = clipImported(first, 59) + "…"
	}
	title := "Imported from " + importLabels[s.source] + ": " + first
	id := agent.NewSessionID(time.Now())
	var cwd any
	if st, err := os.Stat(s.cwd); err == nil && st.IsDir() {
		cwd = s.cwd
	} else {
		s.cwd = ""
	}
	owner, err := connectSessionGateway(8 << 20)
	if err != nil {
		return "", err
	}
	defer owner.socket.CloseNow()
	mutate := func(op string, revision any, payload map[string]any) (map[string]any, error) {
		return owner.call("session.mutate", map[string]any{"session_id": id, "request_id": strings.ReplaceAll(uuid.NewString(), "-", ""), "expected_revision": revision, "operation": op, "payload": payload})
	}
	row := map[string]any{"id": id, "source": "cli", "cwd": cwd, "messages": s.turns}
	receipt, err := mutate("import", 0, map[string]any{"sessions": []any{row}})
	if err != nil {
		return "", err
	}
	if rev, ok := receipt["revision"]; ok {
		_, _ = mutate("rename", rev, map[string]any{"title": title})
	}
	return id, nil
}

func cmdSessionsImport(c *Ctx) int {
	source, path := strArg(c, "from_source"), strArg(c, "path")
	var session foreignSession
	if path == "" {
		picked, ok := pickForeignSession(c, source)
		if !ok {
			return 0
		}
		session = picked
	} else {
		st, err := os.Stat(path)
		if err != nil {
			fmt.Fprintln(c.Stdout, "Error: file not found:", path)
			return 1
		}
		if source == "" {
			if strings.Contains(path, "/.claude/") || strings.HasSuffix(path, ".jsonl") && strings.Contains(path, "claude") {
				source = "claude"
			}
			if strings.Contains(path, "/.codex/") || strings.HasPrefix(filepath.Base(path), "rollout-") {
				source = "codex"
			}
		}
		if source == "" {
			fmt.Fprintln(c.Stdout, "Cannot infer source from path; pass --from claude|codex.")
			return 1
		}
		if !st.Mode().IsRegular() {
			fmt.Fprintln(c.Stdout, "Error: Session file not found:", path)
			return 1
		}
		session = parseForeignSession(source, path)
	}
	id, err := importForeign(session)
	if err != nil {
		fmt.Fprintln(c.Stdout, "Error:", err)
		if path == "" {
			return 0
		}
		return 1
	}
	fmt.Fprintf(c.Stdout, "✓ Imported %s session as %s\n  Continue it with:  hermes --resume %s\n", importLabels[session.source], id, id)
	return 0
}

func resolveForeignResume(c *Ctx) bool {
	ref := strings.ToLower(strings.TrimSpace(strArg(c, "resume")))
	if ref != "@claude" && ref != "@codex" {
		return true
	}
	picked, ok := pickForeignSession(c, ref[1:])
	if !ok {
		return false
	}
	id, err := importForeign(picked)
	if err != nil {
		fmt.Fprintln(c.Stdout, "Error:", err)
		return false
	}
	fmt.Fprintf(c.Stdout, "✓ Imported as %s — resuming it now.\n  (later: hermes --resume %s)\n", id, id)
	c.Args["resume"] = id
	return true
}

func init() { Register("sessions import", cmdSessionsImport) }
