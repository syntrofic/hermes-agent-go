package tuigateway

import (
	"encoding/json"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/profile"
)

// Official methods_profiles.profiles.create — RPC wrapper over profile.Provision (#49).

func init() {
	Register("profiles.create", func(c Conn, rid any, params map[string]any) any {
		name := strings.TrimSpace(strOrEmpty(params["name"]))
		if name == "" {
			_, data := profile.RefusalData(profileEmptyNameErr())
			return ErrData(rid, profile.CodeEmptyName, "name required", data)
		}
		cloneFromRaw := strings.TrimSpace(strOrEmpty(params["clone_from"]))
		var cloneFrom *string
		if cloneFromRaw != "" {
			cloneFrom = &cloneFromRaw
		}
		cloneAll := TruthyDefault(params["clone_all"], false)
		cloneConfig := TruthyDefault(params["clone_config"], false) || (cloneFrom != nil && !cloneAll)
		soul := ""
		if s, ok := params["soul"].(string); ok && strings.TrimSpace(s) != "" {
			soul = s
		}
		model := strings.TrimSpace(strOrEmpty(params["model"]))
		provider := strings.TrimSpace(strOrEmpty(params["provider"]))
		req := profile.Request{
			Name:              name,
			CloneFrom:         cloneFrom,
			CloneAll:          cloneAll,
			CloneConfig:       cloneConfig,
			NoSkills:          TruthyDefault(params["no_skills"], false),
			Description:       strings.TrimSpace(strOrEmpty(params["description"])),
			CloneChannels:     TruthyDefault(params["clone_channels"], false),
			Soul:              soul,
			SyncImports:       TruthyDefault(params["sync_imports"], false),
			Alias:             !TruthyDefault(params["no_alias"], false),
			MirrorCredentials: TruthyDefault(params["mirror_credentials"], true),
			ShareAuth:         TruthyDefault(params["share_auth"], true),
			Model:             model,
			Provider:          provider,
		}
		res, err := profile.Provision(req)
		if err != nil {
			msg, data := profile.RefusalData(err)
			if profile.IsRefusal(err) {
				return ErrData(rid, profile.CodeRefusal, msg, data)
			}
			return ErrData(rid, profile.CodePostFailure, msg, data)
		}
		warnings := res.Warnings
		if warnings == nil {
			warnings = []string{}
		}
		mirrored := res.Mirrored
		if mirrored == nil {
			mirrored = map[string]any{}
		}
		out := map[string]any{
			"ok":           true,
			"name":         name,
			"path":         res.Path,
			"soul_written": soul != "",
			"model_set":    res.ModelSet,
			"mirrored":     mirrored,
			"warnings":     warnings,
		}
		if TruthyDefault(params["report"], false) {
			out["receipt"] = receiptToWire(profile.ReceiptOf(req, res))
		}
		return OK(rid, out)
	})
}

// TruthyDefault is official utils.is_truthy_value(value, default).
func TruthyDefault(v any, def bool) bool {
	if v == nil {
		return def
	}
	if s, ok := v.(string); ok {
		switch strings.ToLower(strings.TrimSpace(s)) {
		case "1", "true", "yes", "on":
			return true
		default:
			return false
		}
	}
	return PyTruthy(v)
}

type emptyNameError struct{}

func (emptyNameError) Error() string       { return "profile name cannot be empty" }
func (emptyNameError) RefusalType() string { return profile.TypeValueError }

func profileEmptyNameErr() error { return emptyNameError{} }

func receiptToWire(r profile.Receipt) map[string]any {
	// Normalize nil slices to [] so wire matches official asdict().
	if r.Warnings == nil {
		r.Warnings = []string{}
	}
	if r.ClonedPlugins == nil {
		r.ClonedPlugins = []string{}
	}
	if r.ChannelsLeftBehind == nil {
		r.ChannelsLeftBehind = []string{}
	}
	if r.SharedChannels == nil {
		r.SharedChannels = []string{}
	}
	if r.Mirrored == nil {
		r.Mirrored = map[string]any{}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return map[string]any{}
	}
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}
