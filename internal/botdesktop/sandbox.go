package botdesktop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

var unsafeLabel = regexp.MustCompile(`[^A-Za-z0-9_.-]`)
var switchMu sync.Mutex
var noSwitch = errors.New("no sandbox image switch is pending for this profile")

func label(name, shared string) string {
	if shared == "" {
		return unsafeLabel.ReplaceAllString(name, "_")
	}
	clean := unsafeLabel.ReplaceAllString(shared, "_")
	return clean[:min(len(clean), 50)] + "-" + digest(shared)[:12]
}

// SwitchSandboxImage pins only the verified current or new image; it never
// creates or deletes containers and never accepts an image from a client.
func (d Desktop) SwitchSandboxImage(ctx context.Context, approve bool) (string, error) {
	switchMu.Lock()
	defer switchMu.Unlock()
	file := filepath.Join(d.Home, "config.yaml")
	raw, err := config.LoadUser(file)
	if err != nil {
		return "", err
	}
	if _, pinned := config.GetNested(raw, []string{"terminal", "docker_image"}); pinned {
		return "", noSwitch
	}
	cfg, err := config.Load(file)
	if err != nil {
		return "", err
	}
	read := func(key string) string {
		v, _ := config.GetNested(cfg, []string{"terminal", key})
		s, _ := v.(string)
		return s
	}
	target := read("docker_image")
	if read("backend") != "docker" || target == "" || os.Getenv("TERMINAL_DOCKER_IMAGE_PINNED") == "1" {
		return "", noSwitch
	}
	if v := os.Getenv("TERMINAL_DOCKER_IMAGE"); v != "" && v != target {
		return "", noSwitch
	}
	docker, err := exec.LookPath("docker")
	if err != nil {
		return "", noSwitch
	}
	id := label(d.settings().name, read("docker_shared_container_key"))
	argv := []string{docker, "ps", "-a", "--filter", "label=hermes-agent=1", "--filter", "label=hermes-profile=" + id, "--format", "{{.Names}}\t{{.Image}}"}
	result := proc.Run(ctx, proc.Cmd{Argv: argv, Env: proc.EnvList(proc.ScrubEnv(proc.EnvironMap(), nil)), Timeout: 10 * time.Second, MaxOutput: 1 << 20})
	if result.Err != nil || result.ExitCode != 0 || result.Truncated {
		return "", noSwitch
	}
	stale := map[string]int{}
	var candidates []string
	for line := range strings.SplitSeq(string(result.Stdout), "\n") {
		_, image, ok := strings.Cut(line, "\t")
		if !ok || image == target || image == "" || strings.ContainsAny(image, "\t\r\n ") {
			continue
		}
		if stale[image] == 0 {
			candidates = append(candidates, image)
		}
		stale[image]++
	}
	if len(candidates) == 0 {
		return "", noSwitch
	}
	chosen := target
	if !approve {
		chosen = candidates[0]
		for _, image := range candidates[1:] {
			if stale[image] > stale[chosen] {
				chosen = image
			}
		}
	}
	if fresh, e := config.LoadUser(file); e != nil {
		return "", e
	} else if _, pinned := config.GetNested(fresh, []string{"terminal", "docker_image"}); pinned {
		return "", noSwitch
	}
	if err := config.WriteConfigKeys(file, config.KV{Key: "terminal.docker_image", Value: chosen}); err != nil {
		return "", err
	}
	return chosen, nil
}
