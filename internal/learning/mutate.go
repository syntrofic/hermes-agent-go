package learning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/curator"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
	"github.com/syntrofic/hermes-agent-go/internal/tools"
)

type Detail struct {
	OK      bool   `json:"ok"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Label   string `json:"label"`
	Content string `json:"content"`
}
type memoryRef struct {
	target, file, digest string
	index                int
}

func parseID(id string) (memoryRef, error) {
	parts := strings.Split(id, ":")
	var ref memoryRef
	bad := fmt.Errorf("bad memory node id: '%s'", id)
	if len(parts) != 3 && len(parts) != 4 {
		return ref, bad
	}
	switch parts[1] {
	case "memory":
		ref.target = "memory"
		ref.file = "MEMORY.md"
	case "profile":
		ref.target = "user"
		ref.file = "USER.md"
	default:
		return ref, bad
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil {
		return ref, bad
	}
	ref.index = n
	if len(parts) == 4 {
		ref.digest = parts[3]
	}
	return ref, nil
}

var stale = errors.New("memory node id is stale — refresh the graph")

func (ref memoryRef) locate(dir string, chunks []string) (int, error) {
	if ref.digest != "" {
		for i, entry := range chunks {
			if fingerprint(entry) == ref.digest {
				return i, nil
			}
		}
		return -1, stale
	}
	other := "memory"
	if ref.target == "memory" {
		other = "user"
	}
	others, _, _ := tools.MemoryEntries(dir, other)
	if ref.index < 0 || ref.index >= len(chunks)+len(others) {
		return -1, fmt.Errorf("memory index %d out of range", ref.index)
	}
	local := ref.index
	if ref.target == "user" {
		local -= len(others)
	}
	if local < 0 || local >= len(chunks) {
		return -1, stale
	}
	return local, nil
}

func skillPath(dir, id string) (string, error) {
	loc, err := skills.Locate(skills.ScanOpts{HermesHome: dir}, id, false)
	if err != nil || loc == nil {
		return "", fmt.Errorf("skill '%s' not found", id)
	}
	st, e := os.Lstat(loc.MD)
	if e != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("SKILL.md missing for '%s'", id)
	}
	return loc.MD, nil
}

func Lookup(dir, id string) (Detail, error) {
	if strings.HasPrefix(id, "memory:") {
		ref, err := parseID(id)
		if err != nil {
			return Detail{}, err
		}
		chunks, _, err := tools.MemoryEntries(dir, ref.target)
		if os.IsNotExist(err) {
			return Detail{}, errors.New(ref.file + " not found")
		}
		if err != nil {
			return Detail{}, err
		}
		i, err := ref.locate(dir, chunks)
		if err != nil {
			return Detail{}, err
		}
		first, _, _ := strings.Cut(chunks[i], "\n")
		return Detail{true, "memory", id, clip(first, 80), chunks[i]}, nil
	}
	path, err := skillPath(dir, id)
	if err != nil {
		return Detail{}, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return Detail{}, err
	}
	return Detail{true, "skill", id, id, strings.TrimPrefix(string(b), "\ufeff")}, nil
}

// Mutate accepts nil for deletion, including a restorable archive for skills.
func Mutate(dir, id string, content *string) (string, error) {
	if strings.HasPrefix(id, "memory:") {
		ref, err := parseID(id)
		if err != nil {
			return "", err
		}
		msg := "deleted memory from " + ref.file
		if content != nil {
			body := strings.TrimSpace(*content)
			if body == "" {
				return "", errors.New("empty memory — use delete to remove it")
			}
			content = &body
			msg = "updated memory in " + ref.file
		}
		err = tools.ChangeMemoryEntry(dir, ref.target, func(entries []string) (int, error) { return ref.locate(dir, entries) }, content)
		if err != nil {
			return "", err
		}
		return msg, nil
	}
	if content != nil {
		raw := tools.SkillManage(map[string]any{"action": "edit", "name": id, "content": *content}, tools.Env{HermesHome: dir})
		var reply struct {
			Success bool
			Error   string
		}
		if err := json.Unmarshal([]byte(raw), &reply); err != nil {
			return "", err
		}
		if !reply.Success {
			if reply.Error == "" {
				reply.Error = "edit failed"
			}
			return "", errors.New(reply.Error)
		}
		return "updated '" + id + "'", nil
	}
	if readUsage(dir)[id]["pinned"] == true {
		return "", fmt.Errorf("'%s' is pinned — unpin it first (hermes curator unpin %s)", id, id)
	}
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, `/\`) || strings.HasPrefix(id, "-") {
		return "", fmt.Errorf("skill '%s' not found", id)
	}
	if _, err := skillPath(dir, id); err != nil {
		return "", err
	}
	if filepath.Clean(dir) == filepath.Clean(home.Dir()) {
		if ok, reason := curator.ArchiveSkill(id); !ok {
			return "", errors.New(reason)
		}
	} else if err := archiveProfile(dir, id); err != nil {
		return "", err
	}
	return fmt.Sprintf("archived '%s' — restore with: hermes curator restore %s", id, id), nil
}

// The curator ledger, suppression list and cron links are process-scoped.
// Run the same binary with a private environment for another profile, never
// change HERMES_HOME underneath concurrent dashboard requests.
func archiveProfile(dir, id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.HasSuffix(exe, ".test") {
		return errors.New("profile archive requires the hermes executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "curator", "archive", id)
	cmd.Env = append(os.Environ(), "HERMES_HOME="+dir, "NO_COLOR=1", "COLUMNS=250")
	out, err := cmd.CombinedOutput()
	if err != nil {
		if reason := strings.TrimSpace(string(out)); reason != "" {
			return errors.New(strings.TrimPrefix(reason, "curator: "))
		}
		return err
	}
	return nil
}
