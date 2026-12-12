package tools

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/checkpoints"
)

var checkpointDestructive = regexp.MustCompile("(?:^|\\s|&&|\\|\\||;|`)(?:rm|rmdir|cp|install|mv|sed -i|truncate|dd|shred|git (?:reset|clean|checkout))\\s|[^>]>[^>]|^>[^>]")

// checkpointPath resolves write targets without letting a missing directory
// or an NT namespace trigger a network lookup during snapshot preflight.
func checkpointPath(raw, cwd, home string) string {
	if raw == "" || isNTNamespacePath(raw) {
		return ""
	}
	return resolveExistingOrJoin(expandPath(raw, cwd, home))
}

func checkpointBefore(name string, args map[string]any, env Env) {
	m := env.Checkpoints
	if m == nil || !m.Enabled {
		return
	}
	switch name {
	case "write_file":
		m.Ensure(checkpointPath(argString(args, "path", ""), env.Cwd, env.Home), "before write_file")
	case "patch":
		if patchShape(args) == "v4a" {
			for _, line := range strings.Split(argString(args, "patch", ""), "\n") {
				value := ""
				for _, header := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move File: "} {
					if strings.HasPrefix(line, header) {
						value = strings.TrimSpace(strings.TrimPrefix(line, header))
						break
					}
				}
				if value == "" {
					continue
				}
				if i := strings.Index(value, " -> "); i >= 0 {
					m.Ensure(checkpointPath(value[:i], env.Cwd, env.Home), "before patch")
					m.Ensure(checkpointPath(value[i+4:], env.Cwd, env.Home), "before patch")
				} else {
					m.Ensure(checkpointPath(value, env.Cwd, env.Home), "before patch")
				}
			}
		} else {
			m.Ensure(checkpointPath(argString(args, "path", ""), env.Cwd, env.Home), "before patch")
		}
	case "terminal":
		command := argString(args, "command", "")
		if !checkpointDestructive.MatchString(command) {
			return
		}
		cwd := env.Cwd
		if env.State != nil && env.State.WorkingDirectory() != "" {
			cwd = env.State.WorkingDirectory()
		}
		if workdir := argString(args, "workdir", ""); workdir != "" {
			cwd = workdir
		}
		m.Ensure(cwd, "before terminal: "+command)
	}
}

func checkpointAfter(name string, env Env, result string) {
	m := env.Checkpoints
	if m == nil || !m.Enabled {
		return
	}
	var data struct {
		Error        string   `json:"error"`
		BytesWritten *int     `json:"bytes_written"`
		Success      bool     `json:"success"`
		NoChange     bool     `json:"no_change"`
		ResolvedPath string   `json:"resolved_path"`
		Modified     []string `json:"files_modified"`
		Created      []string `json:"files_created"`
		Deleted      []string `json:"files_deleted"`
	}
	if json.Unmarshal([]byte(result), &data) != nil {
		return
	}
	if name == "write_file" {
		if data.Error != "" || data.BytesWritten == nil {
			return
		}
		path := data.ResolvedPath
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(env.Cwd, path)
		}
		m.RecordResult(path, checkpoints.FileDigest(path))
		return
	}
	if name != "patch" || data.Error != "" || !data.Success || data.NoChange {
		return
	}
	for _, changed := range append(append(append([]string{}, data.Modified...), data.Created...), data.Deleted...) {
		for _, path := range strings.Split(changed, " -> ") {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(env.Cwd, path)
			}
			// Deleted files carry a marker instead of a content digest so a
			// later user deletion is recognizable as agent-made.
			sum := checkpoints.FileDigest(path)
			if sum == "" {
				sum = "deleted-by-agent"
			}
			m.RecordResult(path, sum)
		}
	}
}
