package tools

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/curator"
)

// SkillEditorPath resolves exactly the writable roots used by skill_manage.
// Project and plugin skill sources are never mutable through the dashboard.
func SkillEditorPath(name string, env Env) (string, bool) {
	loc := findSkill(env, name)
	if loc == nil {
		return "", false
	}
	return filepath.Join(loc.Dir, "SKILL.md"), true
}

// EditUserSkill is the authenticated local editor, distinct from an agent
// requesting skill_manage. The user's own edits remain possible when locked.
func EditUserSkill(create bool, name, content, category string, env Env) map[string]any {
	skillMutation.Lock()
	defer skillMutation.Unlock()
	var result string
	if create {
		if msg := validateSkillName(name); msg != "" {
			return map[string]any{"success": false, "error": msg}
		}
		result = createSkill(name, content, category, env)
	} else {
		result = editSkill(name, content, env)
	}
	var out map[string]any
	if json.Unmarshal([]byte(result), &out) != nil {
		return map[string]any{"success": false, "error": "Failed to edit skill."}
	}
	if out["success"] == true {
		desc := []rune(descriptionOf(content))
		if len(desc) > 120 {
			desc = desc[:120]
		}
		out["_change"] = map[string]any{"description": string(desc)}
	}
	return out
}

func SetUserSkillLock(name string, locked bool, env Env) (key string, ok bool) {
	skillMutation.Lock()
	defer skillMutation.Unlock()
	loc := findSkill(env, name)
	if loc == nil {
		return "", false
	}
	key = filepath.Base(loc.Dir)
	return key, curator.SetLockedAt(env.HermesHome, key, locked)
}

func lockedSkillRefusal(action, name string, env Env) string {
	if action == "create" || name == "" || skillsDir(env) == "" {
		return ""
	}
	usage, err := curator.UsageAt(filepath.Dir(skillsDir(env)))
	if err != nil {
		// Normal user turns retain upstream's best-effort behavior on corrupt
		// records. A scheduled task cannot silently assume the skill is unlocked.
		if !env.NonDispatcher {
			return ""
		}
		return skillManageErr(fmt.Sprintf("Refusing %s for skill '%s': its lock state could not be verified because the skills/.usage.json sidecar is unreadable. Leave the skill alone and tell the user; they can repair the sidecar or move it aside.", action, name), map[string]any{"_locked": true})
	}
	candidates := []string{name, filepath.Base(name)}
	if loc := findSkill(env, name); loc != nil {
		candidates = append(candidates, filepath.Base(loc.Dir))
	}
	for _, key := range candidates {
		if !usage.Locked(key) {
			continue
		}
		return skillManageErr(fmt.Sprintf("Refusing %s: Skill '%s' is locked by the user, so the agent cannot change it: skill_manage, write_file, patch and terminal all refuse. Don't retry or work around it (no copying it under another name); tell the user what you would change. They can unlock it with `hermes curator unlock %s` or the lock switch in Desktop.", action, key, key), map[string]any{"_locked": true})
	}
	return ""
}
