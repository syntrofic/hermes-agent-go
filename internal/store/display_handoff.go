package store

import (
	"encoding/json"
	"strings"
)

func startsWithOfficialHandoffPrefix(text string) bool {
	for _, prefix := range officialHandoffPrefixes {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func classifyHandoffContent(content string) string {
	text := strings.TrimLeft(content, " \t\r\n")
	if i := strings.Index(text, mergedSummaryDelimiter); i >= 0 {
		after := strings.TrimLeft(text[i+len(mergedSummaryDelimiter):], " \t\r\n")
		if startsWithOfficialHandoffPrefix(after) {
			return "merged"
		}
		return ""
	}
	if startsWithOfficialHandoffPrefix(text) {
		return "standalone"
	}
	return ""
}

func isContextSummaryMessage(m Message) bool {
	if m.CompressedSummary {
		return true
	}
	return classifyHandoffContent(m.Content) != ""
}

func isBlankUserContent(content string) bool {
	return strings.TrimSpace(content) == ""
}

func stripContextSummaryHandoff(content string) (string, bool) {
	if strings.Contains(content, mergedSummaryDelimiter) {
		prior := strings.TrimSpace(strings.SplitN(content, mergedSummaryDelimiter, 2)[0])
		if strings.HasPrefix(prior, mergedPriorContextHeader) {
			prior = strings.TrimLeft(prior[len(mergedPriorContextHeader):], " \t\r\n")
		}
		if prior == "" {
			return "", false
		}
		return prior, true
	}
	if strings.Contains(content, summaryEndMarker) {
		prior := strings.TrimLeft(strings.SplitN(content, summaryEndMarker, 2)[1], " \t\r\n")
		if prior == "" {
			return "", false
		}
		return prior, true
	}
	return "", false
}

// splitUserOriginatedTurn is official split_user_originated_turn for string
// content (the shape ACP fixtures persist). Returns whether a handoff scaffold
// was present, the live-view content if any, and whether a live view exists.
func splitUserOriginatedTurn(m Message) (handoff bool, live *string, ok bool) {
	if strings.TrimSpace(m.Role) != "user" {
		return false, nil, false
	}
	isSummary := isContextSummaryMessage(m)
	if isSummary {
		handoff = true
		kind := strings.TrimSpace(m.DisplayKind)
		if kind != "" && kind != "hidden" {
			return true, nil, false
		}
		liveContent, hasLive := stripContextSummaryHandoff(m.Content)
		if !hasLive || isBlankUserContent(liveContent) {
			return true, nil, false
		}
		return true, &liveContent, true
	}
	if kind := strings.TrimSpace(m.DisplayKind); kind != "" && kind != steerDisplayKind {
		return false, nil, false
	}
	if isBlankUserContent(m.Content) {
		return false, nil, false
	}
	c := m.Content
	return false, &c, true
}

func opensWithReplayFrame(content string) bool {
	return strings.HasPrefix(strings.TrimLeft(content, " \t\r\n"), inflightTaskReplayHeader)
}

func displayMetadataFlag(raw, key string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.Contains(raw, key) {
		return false
	}
	var meta map[string]any
	if json.Unmarshal([]byte(raw), &meta) != nil || meta == nil {
		return false
	}
	switch v := meta[key].(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	default:
		return false
	}
}

func restatesInflightRequest(m Message) bool {
	if isContextSummaryMessage(m) {
		shown, ok := stripContextSummaryHandoff(m.Content)
		return ok && opensWithReplayFrame(shown)
	}
	return strings.TrimSpace(m.Role) == "user" && (displayMetadataFlag(m.DisplayMetadata, inflightTaskRestatement) || opensWithReplayFrame(m.Content))
}

func restatedUIDs(m Message) []string {
	if m.CompressedSummary {
		if restatesInflightRequest(m) {
			return absorbedUIDs(m.AbsorbedUIDs)
		}
		return nil
	}
	if strings.TrimSpace(m.Role) != "user" {
		return nil
	}
	scan := inflightTaskReplayHeader
	gate, _, _ := strings.Cut(scan, " \u2014")
	window := m.Content
	if max := len(inflightTaskReplayHeader) + 200; len(window) > max {
		window = window[:max]
	}
	if !(strings.Contains(window, gate) || strings.Contains(m.DisplayMetadata, inflightTaskRestatement)) {
		return nil
	}
	if restatesInflightRequest(m) && m.MessageUID != "" {
		return []string{m.MessageUID}
	}
	return nil
}

func foldSummaryCarrier(m Message, key string, firstByUID map[string]string) string {
	if m.MessageUID == "" {
		return key
	}
	for _, u := range restatedUIDs(m) {
		if first, ok := firstByUID[u]; ok {
			return first
		}
	}
	if m.CompressedSummary {
		if first, ok := firstByUID[m.MessageUID]; ok {
			return first
		}
		return key
	}
	if _, ok := firstByUID[m.MessageUID]; !ok {
		firstByUID[m.MessageUID] = key
	}
	return key
}

func foldSummaryCarrierIdentity(m Message, ident []byte, firstByUID map[string][]byte) []byte {
	if m.MessageUID == "" {
		return ident
	}
	for _, u := range restatedUIDs(m) {
		if first, ok := firstByUID[u]; ok {
			return first
		}
	}
	if m.CompressedSummary {
		if first, ok := firstByUID[m.MessageUID]; ok {
			return first
		}
		return ident
	}
	if _, ok := firstByUID[m.MessageUID]; !ok {
		firstByUID[m.MessageUID] = ident
	}
	return ident
}

func replayFrameGate() string {
	gate, _, _ := strings.Cut(inflightTaskReplayHeader, " \u2014")
	return gate
}

// WithoutReplayFrame is official _without_replay_frame for string content.
func WithoutReplayFrame(content string) string {
	text := strings.TrimLeft(content, " \t\r\n")
	if !strings.HasPrefix(text, inflightTaskReplayHeader) {
		return content
	}
	rest := strings.TrimPrefix(text, inflightTaskReplayHeader)
	return strings.TrimPrefix(rest, "\n")
}

// RestatesInflightRequest is official restates_inflight_request.
func RestatesInflightRequest(m Message) bool {
	return restatesInflightRequest(m)
}
