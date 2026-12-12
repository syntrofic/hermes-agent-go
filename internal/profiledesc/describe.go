// Package profiledesc generates optional descriptions from profile metadata
// and skill names. It never includes credentials or skill contents in prompts.
package profiledesc

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/auxclient"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

var writeLock sync.Mutex
var fences = regexp.MustCompile("(?im)^```(?:json)?\\s*|\\s*```$")

type Outcome struct {
	Profile     string  `json:"profile"`
	OK          bool    `json:"ok"`
	Reason      string  `json:"reason"`
	Description *string `json:"description"`
}

func SkillNames(dir string) []string {
	root := filepath.Join(dir, "skills")
	names := []string{}
	_ = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.Name() != "SKILL.md" || !e.Type().IsRegular() || skills.IsExcludedSkillPath(path, root) {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil || rel == "." {
			return nil
		}
		parts := strings.Split(filepath.ToSlash(rel), "/")
		name := parts[0]
		if len(parts) > 1 {
			name += "/" + parts[len(parts)-1]
		}
		names = append(names, name)
		return nil
	})
	sort.Strings(names)
	return names
}

func safePath(path string) bool {
	info, err := os.Lstat(path)
	return os.IsNotExist(err) || err == nil && info.Mode().IsRegular()
}
func UserAuthored(dir string) bool {
	path := filepath.Join(dir, "profile.yaml")
	if !safePath(path) {
		return true
	}
	m, err := config.LoadUser(path)
	if err != nil {
		return !os.IsNotExist(err)
	}
	if m == nil {
		return false
	}
	d, _ := m.M["description"].(string)
	return strings.TrimSpace(d) != "" && m.M["description_auto"] != true
}
func Save(dir, text string, auto, overwrite bool) error {
	writeLock.Lock()
	defer writeLock.Unlock()
	path := filepath.Join(dir, "profile.yaml")
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !safePath(path) {
		return fmt.Errorf("profile directory is unavailable")
	}
	if auto && !overwrite && UserAuthored(dir) {
		return fmt.Errorf("profile already has a user-authored description (use --overwrite to replace)")
	}
	return config.WriteConfigKeys(path, config.KV{Key: "description", Value: strings.TrimSpace(text)}, config.KV{Key: "description_auto", Value: auto})
}

func modelChoice(dir string) (string, string) {
	model, provider := "(unset)", "(unset)"
	path := filepath.Join(dir, "config.yaml")
	if !safePath(path) {
		return model, provider
	}
	cfg, err := config.LoadUser(path)
	if err != nil || cfg == nil {
		return model, provider
	}
	switch raw := cfg.M["model"].(type) {
	case string:
		if raw != "" {
			model = raw
		}
	case *pyval.Map:
		for _, key := range []string{"default", "model"} {
			if v, _ := raw.M[key].(string); v != "" {
				model = v
				break
			}
		}
		if v, _ := raw.M["provider"].(string); v != "" {
			provider = v
		}
	}
	return model, provider
}

func description(raw string) (string, string) {
	stripped := strings.TrimSpace(fences.ReplaceAllString(strings.TrimSpace(raw), ""))
	first, last := strings.IndexByte(stripped, '{'), strings.LastIndexByte(stripped, '}')
	var payload map[string]any
	var result string
	if first >= 0 && first < last && json.Unmarshal([]byte(stripped[first:last+1]), &payload) == nil {
		text, _ := payload["description"].(string)
		result = strings.TrimSpace(text)
		if result == "" {
			return "", "LLM response missing 'description' field"
		}
	} else {
		if strings.HasPrefix(stripped, "{") {
			return "", "LLM returned malformed/truncated JSON response"
		}
		result, _, _ = strings.Cut(strings.TrimSpace(raw), "\n\n")
		if result == "" {
			return "", "LLM returned an empty response"
		}
	}
	runes := []rune(result)
	return string(runes[:min(280, len(runes))]), ""
}

func Describe(ctx context.Context, name, dir string, overwrite bool) Outcome {
	result := Outcome{Profile: name}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		result.Reason = "profile not found"
		return result
	}
	if !overwrite && UserAuthored(dir) {
		result.Reason = "profile already has a user-authored description (use --overwrite to replace)"
		return result
	}
	model, provider := modelChoice(dir)
	names := SkillNames(dir)
	cap := min(len(names), 60)
	picked := make([]string, cap)
	for i := range picked {
		picked[i] = "  - " + names[i*len(names)/cap]
	}
	list := strings.Join(picked, "\n")
	if list == "" {
		list = "  (no skills installed)"
	}
	user := strings.NewReplacer("{name}", name, "{model}", model, "{provider}", provider, "{skill_count}", strconv.Itoa(len(names)), "{skill_cap}", "60", "{skill_list}", list).Replace(userTemplate)
	temp, tokens := 0.3, 400
	answer, err := auxclient.Call(ctx, auxclient.CallOpts{ResolveOpts: auxclient.ResolveOpts{Task: "profile_describer"}, System: systemPrompt, User: user, Temperature: &temp, MaxTokens: &tokens, Timeout: 60 * time.Second})
	if err != nil {
		result.Reason = "LLM error: APIError"
		if answer.Model == "" {
			result.Reason = "LLM error: AuxiliaryClientUnavailable"
		}
		return result
	}
	text, reason := description(answer.Content)
	if reason != "" {
		result.Reason = reason
		return result
	}
	if err := Save(dir, text, true, overwrite); err != nil {
		result.Reason = "failed to write profile.yaml: " + err.Error()
		return result
	}
	result.OK = true
	result.Description = &text
	result.Reason = "described"
	return result
}
