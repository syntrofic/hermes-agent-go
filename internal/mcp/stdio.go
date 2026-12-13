package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

var stdioInheritEnv = []string{
	"PATH", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "TMPDIR", "TMP", "TEMP",
	"USER", "LOGNAME", "XDG_RUNTIME_DIR", "SYSTEMROOT", "COMSPEC",
	"DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS",
	"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
}

func stdioChildEnv(cfgEnv map[string]string) []string {
	var out []string
	for _, k := range stdioInheritEnv {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	for k, v := range cfgEnv {
		if k == "" {
			continue
		}
		out = append(out, k+"="+v)
	}
	return out
}

func resolveArgv(command string, args []string) ([]string, error) {
	parts, err := splitPOSIX(strings.TrimSpace(command))
	if err != nil || len(parts) == 0 {
		parts = []string{strings.TrimSpace(command)}
	}
	argv := append(parts, args...)
	if argv[0] == "" {
		return nil, fmt.Errorf("missing executable ''")
	}
	if filepath.Base(argv[0]) == argv[0] {
		lp, err := exec.LookPath(argv[0])
		if err != nil {
			return nil, fmt.Errorf("%s", MissingExecutableError(argv[0]))
		}
		argv[0] = lp
	} else if _, err := os.Stat(argv[0]); err != nil {
		return nil, fmt.Errorf("%s", MissingExecutableError(argv[0]))
	}
	return argv, nil
}

type stdioConn struct {
	inventory inventory
	proc      *proc.Process
	stdin     io.WriteCloser
	stdout    *bufio.Reader
	mu        sync.Mutex
	id        atomic.Int64
	err       error
}

func connectStdio(ctx context.Context, s Server) (*Session, error) {
	argv, err := resolveArgv(s.Command, s.Args)
	if err != nil {
		return nil, err
	}
	// Process lifetime is independent of the connect RPC ctx (matches prior exec.Command).
	p, err := proc.Start(context.Background(), proc.Cmd{
		Argv: argv, Dir: s.CWD, Env: stdioChildEnv(s.Env), KeepStdin: true, Grace: time.Second, Drain: time.Second,
	})
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s", MissingExecutableError(argv[0]))
		}
		return nil, err
	}
	if p.Stderr != nil {
		go func() { _, _ = io.Copy(io.Discard, p.Stderr) }()
	}
	c := &stdioConn{proc: p, stdin: p.Stdin, stdout: bufio.NewReader(p.Stdout)}
	sess := &Session{
		Name:        s.Name,
		ProfileHome: s.ProfileHome,
		list: func(ctx context.Context) ([]Tool, error) {
			return c.listTools(ctx)
		},
		call: func(ctx context.Context, name string, args map[string]any) (string, error) {
			return c.callTool(ctx, name, args)
		},
		callRaw: func(ctx context.Context, name string, args map[string]any) (CallToolRawResult, error) {
			return c.callToolRaw(ctx, name, args)
		},
		close: func() error { return c.Close() },
	}
	if err := c.initialize(ctx); err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("%s", SanitizeError(err.Error()))
	}
	tools, err := c.listTools(ctx)
	if err != nil {
		_ = c.Close()
		return nil, fmt.Errorf("%s", SanitizeError(err.Error()))
	}
	sess.Tools = tools
	sess.inventory = c.inventory
	return sess, nil
}

func (c *stdioConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stdin != nil {
		_ = c.stdin.Close()
		c.stdin = nil
	}
	if c.proc != nil {
		c.proc.KillTree()
		_, _ = c.proc.Wait()
		c.proc = nil
	}
	return nil
}

func (c *stdioConn) initialize(ctx context.Context) error {
	err := c.inventory.initialize(ctx, c.rpc, map[string]any{
		"protocolVersion": "2024-11-05",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "hermes-agent-go", "version": "0.23.6"},
	})
	if err != nil {
		return err
	}
	return c.notify("notifications/initialized", map[string]any{})
}

func (c *stdioConn) listTools(ctx context.Context) ([]Tool, error) {
	return toolsFromRPC(ctx, c.rpc)
}

func (c *stdioConn) callTool(ctx context.Context, name string, args map[string]any) (string, error) {
	result, err := c.callToolRaw(ctx, name, args)
	if err != nil {
		return "", err
	}
	return renderRawCallResult(result)
}

func (c *stdioConn) callToolRaw(ctx context.Context, name string, args map[string]any) (CallToolRawResult, error) {
	var zero CallToolRawResult
	if args == nil {
		args = map[string]any{}
	}
	raw, err := c.rpc(ctx, "tools/call", map[string]any{"name": name, "arguments": args})
	if err != nil {
		return zero, err
	}
	var result CallToolRawResult
	if err := json.Unmarshal(raw, &result); err != nil {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			result.Content = []ContentPart{{Type: "text", Text: text}}
			return result, nil
		}
		return zero, err
	}
	return result, nil
}

func renderRawCallResult(result CallToolRawResult) (string, error) {
	var texts []string
	for _, part := range result.Content {
		if part.Type == "" || part.Type == "text" {
			texts = append(texts, part.Text)
		}
	}
	text := strings.Join(texts, "\n")
	if result.IsError {
		return "", fmt.Errorf("%s", firstNonEmpty(text, "MCP tool returned an error"))
	}
	return text, nil
}

func renderCallResult(raw json.RawMessage) (string, error) {
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return strings.TrimSpace(string(raw)), nil
	}
	var texts []string
	for _, c := range parsed.Content {
		if c.Type == "" || c.Type == "text" {
			texts = append(texts, c.Text)
		}
	}
	text := strings.Join(texts, "\n")
	if parsed.IsError {
		return "", fmt.Errorf("%s", firstNonEmpty(text, "MCP tool returned an error"))
	}
	return text, nil
}

func (c *stdioConn) notify(method string, params any) error {
	msg := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		msg["params"] = params
	}
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.stdin.Write(append(b, '\n'))
	return err
}

func (c *stdioConn) rpc(ctx context.Context, method string, params any) (json.RawMessage, error) {
	id := c.id.Add(1)
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	type result struct {
		raw json.RawMessage
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if _, err := c.stdin.Write(append(b, '\n')); err != nil {
			ch <- result{err: err}
			return
		}
		raw, err := c.readJSON()
		ch <- result{raw: raw, err: err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		var resp struct {
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(r.raw, &resp); err != nil {
			return nil, err
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("%s", resp.Error.Message)
		}
		return resp.Result, nil
	}
}

func (c *stdioConn) readJSON() (json.RawMessage, error) {
	// Support newline-delimited JSON (MCP stdio) and optional Content-Length framing.
	for {
		line, err := c.stdout.ReadString('\n')
		if err != nil {
			return nil, err
		}
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(trim), "content-length:") {
			var n int
			_, _ = fmt.Sscanf(trim, "Content-Length: %d", &n)
			if n <= 0 {
				_, _ = fmt.Sscanf(trim, "content-length: %d", &n)
			}
			// consume remaining headers
			for {
				h, err := c.stdout.ReadString('\n')
				if err != nil {
					return nil, err
				}
				if strings.TrimSpace(h) == "" {
					break
				}
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(c.stdout, buf); err != nil {
				return nil, err
			}
			return json.RawMessage(buf), nil
		}
		if strings.HasPrefix(trim, "{") {
			return json.RawMessage(trim), nil
		}
	}
}
