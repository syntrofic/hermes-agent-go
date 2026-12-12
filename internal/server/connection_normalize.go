package server

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Shared on-disk v2 schema used by Electron and the Webapp. Fields absent
// from an edit can differ from fields explicitly submitted as null.
type gatewayRecord = map[string]any

func gatewayText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if !x {
			return ""
		}
	case float64:
		if x == 0 {
			return ""
		}
	case gatewayRecord:
		return "[object Object]"
	case []any:
		parts := make([]string, len(x))
		for i, v := range x {
			if v != nil {
				parts[i] = fmt.Sprint(v)
			}
		}
		return strings.Join(parts, ",")
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func gatewayKindValid(kind string) bool {
	return kind == "local" || kind == "remote" || kind == "cloud" || kind == "ssh"
}

func gatewayLabel(text string, taken map[string]bool) string {
	r := []rune(strings.TrimSpace(text))
	base := string(r[:min(60, len(r))])
	candidate := base
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s %d", base, n)
	}
	return candidate
}

var gatewaySlug = regexp.MustCompile("[^a-z0-9]+")

func gatewayID(label string, ids map[string]bool) string {
	base := strings.Trim(gatewaySlug.ReplaceAllString(strings.ToLower(label), "-"), "-")
	if base == "" {
		base = "connection"
	}
	base = base[:min(48, len(base))]
	id := base
	for n := 2; ids[id] || id == "local"; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

var gatewayScheme = regexp.MustCompile("(?i)^[a-z][a-z0-9+.-]*://")

func gatewayBase(raw any) (string, error) {
	text := gatewayText(raw)
	if text == "" {
		return "", errors.New("Remote gateway URL is required.")
	}
	if !gatewayScheme.MatchString(text) {
		text = "http://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Host, "\\ \r\n\t") {
		return "", errors.New("Remote gateway URL is not valid: Invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("Remote gateway URL must be http:// or https://, got %s:", u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n <= 0 || n > 65535 {
			return "", errors.New("Remote gateway URL is not valid: Port out of range 0-65535")
		}
		if !(n == 80 && u.Scheme == "http" || n == 443 && u.Scheme == "https") {
			host += ":" + strconv.Itoa(n)
		}
	}
	return u.Scheme + "://" + host + strings.TrimRight(u.EscapedPath(), "/"), nil
}

var gatewayHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

func gatewayHeaderAllowed(name string) bool {
	switch strings.ToLower(name) {
	case "authorization", "connection", "content-length", "content-type", "cookie", "host", "origin", "referer", "te", "trailer", "transfer-encoding", "upgrade", "x-hermes-session-token", "proxy-authorization":
		return false
	}
	return gatewayHeaderName.MatchString(name)
}
func gatewayHeaderValue(v string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "").Replace(v))
}
func gatewayEnvelope(value string) gatewayRecord {
	return gatewayRecord{"encoding": "plain", "value": value}
}
func gatewayPlain(raw any) string {
	if s, ok := raw.(string); ok {
		return s
	}
	m, _ := raw.(gatewayRecord)
	if m["encoding"] == "safeStorage" {
		return ""
	}
	s, _ := m["value"].(string)
	return s
}
func normalizedGatewayHeaders(raw any) gatewayRecord {
	fields, _ := raw.(gatewayRecord)
	result := gatewayRecord{}
	for name, value := range fields {
		name = strings.TrimSpace(name)
		if !gatewayHeaderAllowed(name) {
			continue
		}
		switch secret := value.(type) {
		case string:
			if text := gatewayHeaderValue(secret); text != "" {
				result[name] = gatewayEnvelope(text)
			}
		case gatewayRecord:
			enc := gatewayText(secret["encoding"])
			if enc == "" {
				enc = "plain"
			}
			if v, ok := secret["value"].(string); ok && v != "" && (enc == "plain" || enc == "safeStorage") {
				result[name] = gatewayRecord{"encoding": enc, "value": v}
			}
		}
	}
	return result
}

var (
	gatewaySSHUser  = regexp.MustCompile(`(?i)^ssh\s+`)
	gatewaySSHHost  = regexp.MustCompile(`^\[([^\]]+)\](?::(\d+))?$`)
	gatewaySSHPort  = regexp.MustCompile(`^\d+$`)
	gatewaySSHOwner = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

func gatewaySSHFields(dst, src gatewayRecord, stored bool) bool {
	host := strings.TrimSpace(gatewaySSHUser.ReplaceAllString(gatewayText(src["host"]), ""))
	user, port := gatewayText(src["user"]), gatewayText(src["port"])
	if before, after, ok := strings.Cut(host, "@"); ok && before != "" {
		if user == "" {
			user = before
		}
		host = after
	}
	if m := gatewaySSHHost.FindStringSubmatch(host); len(m) > 0 {
		host = m[1]
		if !gatewaySSHPort.MatchString(port) {
			port = m[2]
		}
	} else if strings.Count(host, ":") == 1 {
		if name, value, _ := strings.Cut(host, ":"); gatewaySSHPort.MatchString(value) {
			host = name
			if !gatewaySSHPort.MatchString(port) {
				port = value
			}
		}
	}
	if host == "" {
		return false
	}
	dst["host"] = host
	if user != "" {
		dst["user"] = user
	}
	if n, err := strconv.Atoi(port); err == nil && n > 0 && n <= 65535 && n != 22 {
		dst["port"] = n
	}
	for _, field := range []string{"keyPath", "remoteHermesPath"} {
		if value := gatewayText(src[field]); value != "" {
			dst[field] = value
		}
	}
	if profile := gatewayText(src["remoteProfile"]); profileIDRe.MatchString(profile) && !slices.Contains([]string{"hermes", "test", "tmp", "root", "sudo"}, profile) {
		dst["remoteProfile"] = profile
	}
	if token, ok := src["token"]; ok {
		dst["token"] = token
	}
	if stored {
		kept := gatewayRecord{}
		owners, _ := src["ownerTokens"].(gatewayRecord)
		for k, v := range owners {
			if gatewaySSHOwner.MatchString(k) && v != nil {
				kept[k] = v
			}
		}
		if len(kept) > 0 {
			dst["ownerTokens"] = kept
		}
	}
	return true
}

func gatewayRemoteFields(dst, src gatewayRecord, stored bool) {
	kind := dst["kind"]
	mode := "token"
	if src["authMode"] == "oauth" || kind == "cloud" && (!stored || src["token"] == nil || src["token"] == "") {
		mode = "oauth"
	}
	dst["authMode"] = mode
	if token, ok := src["token"]; ok && (stored || kind == "remote" && mode == "token") {
		dst["token"] = token
	}
	if headers := normalizedGatewayHeaders(src["headers"]); len(headers) > 0 {
		dst["headers"] = headers
	}
	if kind == "cloud" {
		for _, field := range []string{"name", "org"} {
			if value := gatewayText(src[field]); value != "" {
				dst[field] = value
			}
		}
	}
}

func normalizeGatewayRegistry(raw gatewayRecord) gatewayRecord {
	taken, ids := map[string]bool{}, map[string]bool{}
	entries, quarantine := []any{}, []any{}
	keep := func(reason string, v any) {
		if reason == "" {
			reason = "unknown"
		}
		if len(quarantine) < 20 {
			quarantine = append(quarantine, gatewayRecord{"reason": reason, "entry": v})
		}
	}
	prior, _ := raw["quarantined"].([]any)
	for _, item := range prior {
		q, _ := item.(gatewayRecord)
		if v, ok := q["entry"]; ok {
			keep(gatewayText(q["reason"]), v)
		}
	}
	source, _ := raw["connections"].([]any)
	hasLocal := false
	for _, item := range source {
		row, ok := item.(gatewayRecord)
		if !ok {
			if _, array := item.([]any); array {
				keep("entry-unrecognized-kind", item)
			} else if item != nil && item != false && item != "" && item != float64(0) {
				keep("entry-malformed", item)
			}
			continue
		}
		kind := gatewayText(row["kind"])
		if !gatewayKindValid(kind) {
			keep("entry-unrecognized-kind", item)
			continue
		}
		label := gatewayText(row["label"])
		if label == "" {
			if kind == "ssh" {
				label = gatewayText(row["host"])
			} else if u, err := url.Parse(gatewayText(row["url"])); err == nil && u.Scheme != "" && u.Hostname() != "" {
				label = strings.ToLower(u.Hostname())
				if strings.Contains(label, ":") {
					label = "[" + label + "]"
				}
				if p := u.Port(); p != "" && p != "80" && p != "443" {
					label += ":" + p
				}
			}
			if label == "" {
				label = kind
			}
		}
		label = gatewayLabel(label, taken)
		id := gatewayText(row["id"])
		if kind == "local" {
			id = "local"
		} else if id == "" || id == "local" || ids[id] {
			id = gatewayID(label, ids)
		}
		if ids[id] {
			continue
		}
		taken[strings.ToLower(label)], ids[id] = true, true
		clean := gatewayRecord{"kind": kind, "label": label, "id": id}
		switch kind {
		case "local":
			hasLocal = true
		case "ssh":
			if !gatewaySSHFields(clean, row, true) {
				keep("entry-missing-ssh-host", row)
				continue
			}
		case "remote", "cloud":
			address := gatewayText(row["url"])
			if address == "" {
				keep("entry-missing-url", row)
				continue
			}
			if u, err := url.Parse(address); err == nil && u.User != nil {
				keep("entry-invalid-url", row)
				continue
			}
			clean["url"] = address
			gatewayRemoteFields(clean, row, true)
		}
		entries = append(entries, clean)
	}
	if !hasLocal {
		entries = append([]any{gatewayRecord{"id": "local", "kind": "local", "label": "This device"}}, entries...)
	}
	valid := map[string]bool{}
	for _, e := range entries {
		valid[e.(gatewayRecord)["id"].(string)] = true
	}
	primary, last, mode := gatewayText(raw["primary"]), gatewayText(raw["lastUsed"]), "primary"
	if !valid[primary] {
		primary = "local"
	}
	if !valid[last] {
		last = primary
	}
	if raw["launchMode"] == "last-used" {
		mode = "last-used"
	}
	doc := gatewayRecord{"version": 2, "connections": entries, "primary": primary, "lastUsed": last, "launchMode": mode}
	if len(quarantine) > 0 {
		doc["quarantined"] = quarantine
	}
	return doc
}

func gatewayFind(doc gatewayRecord, id string) gatewayRecord {
	entries, _ := doc["connections"].([]any)
	for _, e := range entries {
		if row, ok := e.(gatewayRecord); ok && row["id"] == id {
			return row
		}
	}
	return nil
}

func gatewayMergeEdit(input, old gatewayRecord) gatewayRecord {
	data := maps.Clone(input)
	if old == nil || input["kind"] != old["kind"] {
		return data
	}
	fields := []string{"url", "authMode", "org", "host", "keyPath", "remoteHermesPath", "remoteProfile", "headers"}
	if gatewayText(input["host"]) == "" {
		fields = append(fields, "user", "port")
	}
	if input["kind"] == "cloud" {
		next, err := gatewayBase(input["url"])
		prev, _ := gatewayBase(old["url"])
		if _, set := input["url"]; !set || err == nil && next == prev {
			fields = append(fields, "name")
		}
	}
	for _, key := range fields {
		if _, provided := data[key]; !provided {
			if v, ok := old[key]; ok {
				data[key] = v
			}
		}
	}
	return data
}

func gatewaySSHKey(row gatewayRecord) string {
	port := gatewayText(row["port"])
	if port == "" {
		port = "22"
	}
	return strings.ToLower(gatewayText(row["user"])+"@"+gatewayText(row["host"])) + ":" + port + "::" + gatewayText(row["remoteProfile"])
}

func gatewayNormalizeEdit(data, reg gatewayRecord) (gatewayRecord, error) {
	id, kind, label := gatewayText(data["id"]), gatewayText(data["kind"]), gatewayText(data["label"])
	if label == "" {
		return nil, errors.New(`Every connection needs a name. Give this instance a device name (e.g. "Homelab", "Work laptop").`)
	}
	if utf8.RuneCountInString(label) > 64 {
		return nil, errors.New("Connection name is too long (max 64 characters).")
	}
	ids := map[string]bool{}
	entries := reg["connections"].([]any)
	for _, v := range entries {
		e := v.(gatewayRecord)
		ids[e["id"].(string)] = true
		if e["id"] != id && strings.EqualFold(gatewayText(e["label"]), label) {
			return nil, fmt.Errorf(`A connection named "%s" already exists. Connection names must be unique.`, e["label"])
		}
	}
	if kind == "local" {
		return gatewayRecord{"id": "local", "kind": "local", "label": label}, nil
	}
	if id == "local" {
		return nil, errors.New(`The id "local" is reserved for the local connection.`)
	}
	if id == "" {
		id = gatewayID(label, ids)
	}
	clean := gatewayRecord{"kind": kind, "id": id, "label": label}
	switch kind {
	case "ssh":
		if !gatewaySSHFields(clean, data, false) {
			return nil, errors.New("SSH connections need a host.")
		}
	case "remote", "cloud":
		address, err := gatewayBase(data["url"])
		if err != nil {
			return nil, err
		}
		clean["url"] = address
		gatewayRemoteFields(clean, data, false)
	default:
		if data["kind"] == nil {
			kind = "undefined"
		}
		return nil, fmt.Errorf("Unknown connection kind: %s", kind)
	}
	for _, v := range entries {
		e := v.(gatewayRecord)
		if e["id"] == id {
			continue
		}
		if kind == "ssh" && e["kind"] == "ssh" && gatewaySSHKey(clean) == gatewaySSHKey(e) {
			return nil, fmt.Errorf(`A connection to this SSH host already exists ("%s").`, e["label"])
		}
		if (kind == "remote" || kind == "cloud") && (e["kind"] == "remote" || e["kind"] == "cloud") && strings.EqualFold(strings.TrimRight(gatewayText(e["url"]), "/"), gatewayText(clean["url"])) {
			return nil, fmt.Errorf(`A connection to this gateway URL already exists ("%s").`, e["label"])
		}
	}
	return clean, nil
}
