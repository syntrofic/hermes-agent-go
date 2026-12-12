package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

const (
	savedGatewayName   = "gateway-connections.json"
	savedGatewayTokens = "gateway-connection-tokens.json"
)

type gatewayStore struct{ root string }
type gatewayStoreError struct {
	code    int
	message string
}

func (e *gatewayStoreError) Error() string { return e.message }
func connectionMissing(id string) error {
	return &gatewayStoreError{404, fmt.Sprintf(`No connection with id "%s".`, id)}
}
func connectionBusy() error {
	return &gatewayStoreError{503, "gateway connections store is busy or unreadable"}
}

func readGatewayDoc(path string) (gatewayRecord, []byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return nil, nil, connectionBusy()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, connectionBusy()
	}
	var doc gatewayRecord
	if err = json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &doc); err != nil || doc == nil {
		return nil, data, nil
	}
	return doc, nil, nil
}

func writeGatewayDoc(path string, doc gatewayRecord, corrupt []byte, owns func() bool) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".gateway-connections-*")
	if err != nil {
		return connectionBusy()
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(doc)
	if err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil || !owns() || !dashboardFileAllowed(path) {
		return connectionBusy()
	}
	if corrupt != nil {
		backup, err := os.OpenFile(fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixMilli()), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return connectionBusy()
		}
		_, err = backup.Write(corrupt)
		if e := backup.Close(); err != nil || e != nil {
			return connectionBusy()
		}
	}
	if !owns() || os.Rename(tmp.Name(), path) != nil {
		return connectionBusy()
	}
	return nil
}

// The lock protocol is shared with Desktop and ui-preferences. A registry
// writer releases it before doing a transaction on the token file.
func (s gatewayStore) update(ctx context.Context, name string, change func(gatewayRecord) (gatewayRecord, error)) error {
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return connectionBusy()
	}
	path := filepath.Join(s.root, name)
	owns, unlock, err := lockPreferences(ctx, path)
	if err != nil {
		return connectionBusy()
	}
	defer unlock()
	doc, corrupt, err := readGatewayDoc(path)
	if err != nil {
		return err
	}
	updated, err := change(doc)
	if err != nil || updated == nil {
		return err
	}
	rev, _ := doc["revision"].(float64)
	updated["revision"] = int64(rev) + 1
	if ctx.Err() != nil {
		return connectionBusy()
	}
	return writeGatewayDoc(path, updated, corrupt, owns)
}

func (s gatewayStore) read() (gatewayRecord, error) {
	doc, _, err := readGatewayDoc(filepath.Join(s.root, savedGatewayName))
	if err != nil {
		return nil, err
	}
	return normalizeGatewayRegistry(doc), nil
}
func (s gatewayStore) entry(id string) (gatewayRecord, error) {
	doc, err := s.read()
	if err != nil {
		return nil, err
	}
	row := gatewayFind(doc, id)
	if row == nil {
		return nil, connectionMissing(id)
	}
	return row, nil
}

func gatewayPublicEntry(entry gatewayRecord) gatewayRecord {
	view := maps.Clone(entry)
	for _, k := range []string{"token", "headers", "ownerTokens"} {
		delete(view, k)
	}
	token := []rune(gatewayPlain(entry["token"]))
	view["tokenSet"] = len(token) > 0
	view["tokenPreview"] = nil
	if len(token) > 8 {
		view["tokenPreview"] = "..." + string(token[len(token)-6:])
	} else if len(token) > 0 {
		view["tokenPreview"] = "set"
	}
	headers, _ := entry["headers"].(gatewayRecord)
	names := []string{}
	for name := range headers {
		names = append(names, name)
	}
	slices.Sort(names)
	view["headerNames"] = names
	return view
}

func gatewayPublicRegistry(reg gatewayRecord) gatewayRecord {
	out := gatewayRecord{"version": 2, "primary": reg["primary"], "lastUsed": reg["lastUsed"], "launchMode": reg["launchMode"], "secureTokenStorage": true}
	entries, quarantine := []any{}, []any{}
	for _, v := range reg["connections"].([]any) {
		entries = append(entries, gatewayPublicEntry(v.(gatewayRecord)))
	}
	prior, _ := reg["quarantined"].([]any)
	for _, v := range prior {
		q := v.(gatewayRecord)
		row, _ := q["entry"].(gatewayRecord)
		label, _ := row["label"].(string)
		quarantine = append(quarantine, gatewayRecord{"reason": q["reason"], "label": label})
	}
	out["connections"], out["quarantined"] = entries, quarantine
	return out
}

// Only retain a saved secret when the destination remains the same.
// A remote edit receives fresh values or explicit nulls for retained headers.
func saveGatewayEntry(reg, payload gatewayRecord) (gatewayRecord, error) {
	data := maps.Clone(payload)
	id := gatewayText(data["id"])
	if strings.ContainsAny(id, "/\\?#\n\r") || len(id) > 128 {
		return nil, errors.New("Invalid connection id.")
	}
	old := gatewayFind(reg, id)
	incoming, _ := data["token"].(string)
	delete(data, "token")
	sameDestination := old != nil && data["kind"] == old["kind"]
	if next, changed := data["url"]; sameDestination && changed {
		before, _ := gatewayBase(old["url"])
		after, err := gatewayBase(next)
		sameDestination = err == nil && before == after
	}
	if data["kind"] == "ssh" && sameDestination {
		next := gatewayRecord{}
		sameDestination = gatewaySSHFields(next, gatewayMergeEdit(data, old), false) && gatewaySSHKey(next) == gatewaySSHKey(old)
	}
	if strings.TrimSpace(incoming) != "" {
		data["token"] = gatewayEnvelope(strings.TrimSpace(incoming))
	} else if sameDestination && old["token"] != nil {
		data["token"] = old["token"]
	}
	if raw, ok := payload["headers"].(gatewayRecord); ok {
		prior, _ := old["headers"].(gatewayRecord)
		headers := gatewayRecord{}
		for name, value := range raw {
			name = strings.TrimSpace(name)
			if value == nil && sameDestination {
				headers[name] = prior[name]
			} else if s, ok := value.(string); ok && strings.TrimSpace(s) != "" {
				headers[name] = gatewayEnvelope(gatewayHeaderValue(s))
			} else if _, ok := value.(gatewayRecord); ok {
				headers[name] = value
			}
		}
		data["headers"] = headers
	} else if !sameDestination {
		data["headers"] = gatewayRecord{}
	}
	entry, err := gatewayNormalizeEdit(gatewayMergeEdit(data, old), reg)
	if err != nil {
		return nil, err
	}
	if entry["kind"] == "remote" && entry["authMode"] != "oauth" && gatewayPlain(entry["token"]) == "" {
		env, _ := entry["token"].(gatewayRecord)
		if !sameDestination || env["encoding"] != "safeStorage" || gatewayText(env["value"]) == "" {
			return nil, errors.New("Remote gateway session token is required.")
		}
	}
	if sameDestination && entry["kind"] == "ssh" && old["ownerTokens"] != nil {
		entry["ownerTokens"] = old["ownerTokens"]
	}
	entries := reg["connections"].([]any)
	for i, v := range entries {
		if v.(gatewayRecord)["id"] == entry["id"] {
			entries[i] = entry
			return entry, nil
		}
	}
	reg["connections"] = append(entries, entry)
	return entry, nil
}

func gatewayEdit(reg gatewayRecord, action, id string, payload gatewayRecord) (gatewayRecord, error) {
	switch action {
	case "save":
		return saveGatewayEntry(reg, payload)
	case "launch-mode":
		mode := gatewayText(payload["mode"])
		if mode != "primary" && mode != "last-used" {
			return nil, fmt.Errorf(`Unknown connection launch mode "%s".`, mode)
		}
		reg["launchMode"] = mode
		return nil, nil
	case "last-used":
		id = gatewayText(payload["id"])
	}
	current := gatewayFind(reg, id)
	if current == nil {
		return nil, connectionMissing(id)
	}
	switch action {
	case "last-used":
		reg["lastUsed"] = id
	case "primary":
		reg["primary"] = id
	case "remove":
		if current["kind"] == "local" {
			return nil, errors.New("The local connection cannot be removed.")
		}
		if reg["primary"] == id {
			reg["primary"] = "local"
		}
		if reg["lastUsed"] == id {
			reg["lastUsed"] = reg["primary"]
		}
		reg["connections"] = slices.DeleteFunc(reg["connections"].([]any), func(v any) bool { return v.(gatewayRecord)["id"] == id })
	default:
		return nil, errors.New("Unknown connection operation.")
	}
	return nil, nil
}

func (s gatewayStore) mutate(ctx context.Context, action, id string, payload gatewayRecord) (gatewayRecord, []string, error) {
	var answer gatewayRecord
	var gone []string
	err := s.update(ctx, savedGatewayName, func(doc gatewayRecord) (gatewayRecord, error) {
		before := normalizeGatewayRegistry(doc)
		after := normalizeGatewayRegistry(doc)
		saved, err := gatewayEdit(after, action, id, payload)
		if err != nil {
			return nil, err
		}
		after = normalizeGatewayRegistry(after)
		answer = gatewayRecord{"ok": true, "registry": gatewayPublicRegistry(after)}
		if saved != nil {
			answer["connection"] = gatewayPublicEntry(saved)
		}
		if doc != nil && reflect.DeepEqual(before, after) {
			return nil, nil
		}
		for _, k := range []string{"importedFrom", "importNotices", "quarantinedOverflow"} {
			if v, ok := doc[k]; ok {
				after[k] = v
			}
		}
		for _, v := range before["connections"].([]any) {
			old := v.(gatewayRecord)
			key := old["id"].(string)
			next := gatewayFind(after, key)
			if next == nil || old["url"] != next["url"] || old["authMode"] != next["authMode"] {
				gone = append(gone, key)
			}
		}
		return after, nil
	})
	if err == nil && len(gone) > 0 {
		err = s.update(ctx, savedGatewayTokens, func(doc gatewayRecord) (gatewayRecord, error) {
			tokens, _ := doc["tokens"].(gatewayRecord)
			changed := false
			for _, key := range gone {
				if _, ok := tokens[key]; ok {
					delete(tokens, key)
					changed = true
				}
			}
			if !changed {
				return nil, nil
			}
			return doc, nil
		})
	}
	return answer, gone, err
}

func (s gatewayStore) tokens(row gatewayRecord) (gatewayRecord, error) {
	if row["authMode"] != "oauth" {
		return nil, nil
	}
	base, err := gatewayBase(row["url"])
	if err != nil {
		return nil, err
	}
	doc, _, err := readGatewayDoc(filepath.Join(s.root, savedGatewayTokens))
	if err != nil {
		return nil, err
	}
	tokens, _ := doc["tokens"].(gatewayRecord)
	pair, _ := tokens[gatewayText(row["id"])].(gatewayRecord)
	if pair == nil {
		unbound, _ := doc["unbound"].(gatewayRecord)
		pair, _ = unbound[base].(gatewayRecord)
		if pair != nil {
			pair["baseUrl"] = base
		}
	}
	issued, _ := gatewayBase(pair["baseUrl"])
	if base != issued || gatewayText(pair["accessToken"]) == "" {
		return nil, nil
	}
	return pair, nil
}

func (s gatewayStore) writeTokens(ctx context.Context, id, issuer string, pair gatewayRecord) error {
	return s.update(ctx, savedGatewayTokens, func(doc gatewayRecord) (gatewayRecord, error) {
		row, err := s.entry(id)
		if err != nil {
			return nil, err
		}
		base, _ := gatewayBase(row["url"])
		if pair != nil && (row["authMode"] != "oauth" || base == "" || base != issuer || gatewayText(pair["accessToken"]) == "") {
			return nil, errors.New("The connection changed while signing in; sign in again.")
		}
		if doc == nil {
			doc = gatewayRecord{}
		}
		doc["version"] = 1
		for _, k := range []string{"tokens", "unbound", "undecrypted"} {
			if _, ok := doc[k].(gatewayRecord); !ok {
				doc[k] = gatewayRecord{}
			}
		}
		tokens := doc["tokens"].(gatewayRecord)
		delete(doc["unbound"].(gatewayRecord), base)
		if pair == nil {
			delete(tokens, id)
		} else {
			pair["baseUrl"] = base
			tokens[id] = pair
		}
		return doc, nil
	})
}
