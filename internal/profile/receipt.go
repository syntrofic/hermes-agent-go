package profile

import (
	"os"
	"path/filepath"
)

// ReceiptOf builds ProfileCreateReceipt.of(request, result).
func ReceiptOf(req Request, res Result) Receipt {
	launch := activeProfileName()
	source := launch
	if req.CloneFrom != nil {
		source = *req.CloneFrom
	} else if req.CloneAll || req.CloneConfig {
		source = launch
	}
	var skillsSynced *int
	optedOut := false
	if res.SkillsSeeded != nil {
		if v, ok := res.SkillsSeeded["skipped_opt_out"].(bool); ok {
			optedOut = v
		}
		if copied, ok := res.SkillsSeeded["copied"].([]string); ok {
			n := len(copied)
			skillsSynced = &n
		}
	}
	var aliasPath, aliasCol *string
	if res.AliasPath != "" {
		aliasPath = &res.AliasPath
	}
	if res.AliasCollision != "" {
		aliasCol = &res.AliasCollision
	}
	r := Receipt{
		Path:               res.Path,
		DisplayPath:        DisplayHome(res.Path),
		LaunchLabel:        launch,
		SourceLabel:        source,
		SkillsSynced:       skillsSynced,
		SkillsOptedOut:     optedOut,
		AliasPath:          aliasPath,
		AliasCollision:     aliasCol,
		Mirrored:           res.Mirrored,
		Warnings:           append([]string(nil), res.Warnings...),
		ClonedPlugins:      nil,
		ChannelsLeftBehind: nil,
		SharedChannels:     nil,
	}
	if !req.Fresh() {
		r.ClonedPlugins = clonedPluginNames(res.Path)
		if !req.CloneAll {
			if mp := clonedMemoryProvider(res.Path); mp != "" {
				r.MemoryProvider = &mp
			}
		}
		src, err := resolveCloneSource(req.CloneFrom)
		if err == nil && src != "" {
			if req.CloneChannels {
				r.SharedChannels = nil
			} else {
				r.ChannelsLeftBehind = channelPlatformsConfigured(src)
			}
		}
	}
	return r
}

func clonedPluginNames(dir string) []string {
	ents, err := os.ReadDir(filepath.Join(dir, "plugins"))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.Name() == "" || e.Name()[0] == '.' {
			continue
		}
		if e.IsDir() || (e.Type()&os.ModeSymlink != 0) {
			out = append(out, e.Name())
		}
	}
	return out
}

func clonedMemoryProvider(dir string) string {
	provider := activeMemoryProvider(readYAMLMap(filepath.Join(dir, "config.yaml")))
	if provider == "" {
		return ""
	}
	if isDir(filepath.Join(dir, provider)) || exists(filepath.Join(dir, provider+".json")) {
		return provider
	}
	return ""
}

// RefuseCreateArgs is _refuse_create_args before any create.
func RefuseCreateArgs(req Request, noCredentials bool) error {
	if req.CloneFrom != nil && *req.CloneFrom == "" {
		return valueError{msg: "profile name cannot be empty"}
	}
	cloned := req.CloneFrom != nil || req.CloneConfig || req.CloneAll
	if cloned && noCredentials {
		return valueError{msg: "--no-credentials cannot be combined with --clone / --clone-from / --clone-all (a clone copies the source's keys); create without cloning instead."}
	}
	return nil
}
