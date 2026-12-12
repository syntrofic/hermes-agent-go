package codexruntime

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

type plugin struct {
	Name    string
	Enabled bool
}
type object = map[string]any

func nativePlugins(result object) ([]plugin, error) {
	raw := result["marketplaces"]
	if raw == nil {
		return nil, nil
	}
	markets, ok := raw.([]any)
	if !ok {
		return nil, errors.New("plugin/list response missing 'marketplaces'")
	}
	var out []plugin
	seen := map[string]bool{}
	for _, item := range markets {
		m, _ := item.(object)
		name, _ := m["name"].(string)
		if name == "" {
			name = "openai-curated"
		}
		plugins, _ := m["plugins"].([]any)
		for _, entry := range plugins {
			p, _ := entry.(object)
			id, _ := p["name"].(string)
			if p["installed"] != true || id == "" {
				continue
			}
			if state, _ := p["availability"].(string); state != "" && !strings.EqualFold(state, "AVAILABLE") {
				continue
			}
			key := id + "@" + name
			if !seen[key] {
				seen[key] = true
				out = append(out, plugin{key, p["enabled"] != false})
			}
		}
	}
	return out, nil
}

// The catalogue query only needs the executable, local Codex profile and basic
// locale. Do not forward dashboard, gateway, task or unrelated provider secrets.
func discoveryEnv(root string) []string {
	env := []string{"CODEX_HOME=" + root, "RUST_LOG=warn"}
	for _, name := range strings.Fields("HOME PATH USERPROFILE SystemRoot TMPDIR TMP TEMP LANG LC_ALL SSL_CERT_FILE SSL_CERT_DIR") {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}

func query(parent context.Context, binary, root string) ([]plugin, error) {
	ctx, cancel := context.WithTimeout(parent, 18*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "app-server")
	cmd.Env = discoveryEnv(root)
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return nil, e
	}
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return nil, e
	}
	cmd.Stderr = io.Discard
	if e = cmd.Start(); e != nil {
		return nil, fmt.Errorf("plugin/list query failed: %w", e)
	}
	defer func() { stdin.Close(); cancel(); stdout.Close(); _ = cmd.Wait() }()
	stop := context.AfterFunc(ctx, func() { stdout.Close(); stdin.Close() })
	defer stop()
	reader := bufio.NewScanner(stdout)
	reader.Buffer(make([]byte, 65536), 32<<20)
	enc := json.NewEncoder(stdin)
	call := func(id int, method string, params object) (object, error) {
		if e := enc.Encode(object{"id": id, "method": method, "params": params}); e != nil {
			return nil, e
		}
		for reader.Scan() {
			var msg object
			if json.Unmarshal(reader.Bytes(), &msg) != nil || msg["id"] != float64(id) || msg["method"] != nil {
				continue
			}
			if _, ok := msg["error"]; ok {
				return nil, errors.New("codex app-server rejected " + method)
			}
			result, ok := msg["result"].(object)
			if !ok {
				return nil, errors.New("invalid response to " + method)
			}
			return result, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e := reader.Err(); e != nil {
			return nil, e
		}
		return nil, errors.New("codex app-server closed the connection")
	}
	if _, err := call(1, "initialize", object{"clientInfo": object{"name": "hermes-migration", "title": "Hermes Agent", "version": "0.1"}, "capabilities": object{}}); err != nil {
		return nil, fmt.Errorf("plugin/list query failed: %w", err)
	}
	if err := enc.Encode(object{"method": "initialized", "params": object{}}); err != nil {
		return nil, fmt.Errorf("plugin/list query failed: %w", err)
	}
	timer := time.AfterFunc(8*time.Second, cancel)
	defer timer.Stop()
	result, e := call(2, "plugin/list", object{})
	if e != nil {
		return nil, fmt.Errorf("plugin/list query failed: %w", e)
	}
	return nativePlugins(result)
}
