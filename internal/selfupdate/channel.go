// Package selfupdate implements source-checkout updates for the Go distribution.
package selfupdate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/oauth"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

type Install struct {
	Root, Binary  string
	Git, Packaged bool
}

func Detect(binary string) Install {
	if v, err := filepath.Abs(binary); err == nil {
		binary = v
	}
	if v, err := filepath.EvalSymlinks(binary); err == nil {
		binary = v
	}
	dir := filepath.Dir(binary)
	i := Install{Binary: binary, Root: dir, Packaged: filepath.Base(dir) == "hermes-go" && strings.EqualFold(filepath.Base(filepath.Dir(dir)), "resources")}
	if filepath.Base(dir) == "dist" {
		candidate := filepath.Dir(dir)
		if b, e := os.ReadFile(filepath.Join(candidate, "go.mod")); e == nil && strings.HasPrefix(string(b), "module github.com/syntrofic/hermes-agent-go\n") {
			i.Root = candidate
			if _, err := os.Stat(filepath.Join(candidate, ".git")); err == nil {
				i.Git = true
			}
		}
	}
	return i
}
func (i Install) ID() string { return fmt.Sprintf("%x", sha256.Sum256([]byte(i.Root)))[:16] }
func (i Install) Kind() string {
	if i.Packaged {
		return "desktop"
	}
	if i.Git {
		return "git"
	}
	return "binary"
}

var channelName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
var reserved = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])$`)

func ValidChannel(v string) bool {
	return len(v) <= 32 && channelName.MatchString(v) && !reserved.MatchString(v)
}
func (i Install) Channel(path string) (string, error) {
	c, err := config.LoadUser(path)
	if err != nil {
		return "", err
	}
	if c != nil {
		if raw, ok := config.GetNested(c, []string{"update", "installs", i.ID(), "channel"}); ok && raw != nil {
			ch, _ := raw.(string)
			if !ValidChannel(ch) {
				return "", errors.New("Invalid channel name")
			}
			return ch, nil
		}
	}
	return "main", nil
}
func (i Install) SetChannel(path, ch string) error {
	if !ValidChannel(ch) {
		return errors.New("Invalid channel name")
	}
	if i.Packaged {
		return errors.New("channels don't apply here; updates are owned by the desktop package")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	unlock, err := oauth.FileLock(path+".update.lock", 5*time.Second, "The update channel record is locked.")
	if err != nil {
		return err
	}
	defer unlock()
	c, err := config.LoadUser(path)
	if err != nil {
		return err
	}
	rec := pyval.NewMap()
	if c != nil {
		for _, keys := range [][]string{{"update"}, {"update", "installs"}, {"update", "installs", i.ID()}} {
			if v, ok := config.GetNested(c, keys); ok && v != nil {
				m, ok := v.(*pyval.Map)
				if !ok {
					return fmt.Errorf("config key '%s' is not a mapping", strings.Join(keys, "."))
				}
				if len(keys) == 3 {
					rec = m
				}
			}
		}
	}
	rec.Set("path", i.Root)
	rec.Set("channel", ch)
	return config.WriteConfigKeys(path, config.KV{Key: "update.installs." + i.ID(), Value: rec})
}
