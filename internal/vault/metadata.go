package vault

func metaDict(rec map[string]any) map[string]any {
	out := map[string]any{
		"id":         str(rec["id"]),
		"kind":       str(rec["kind"]),
		"label":      str(rec["label"]),
		"origin":     rec["origin"],
		"created_at": str(rec["created_at"]),
	}
	if id := rec["identifier"]; id != nil && str(id) != "" {
		out["identifier"] = id
		out["identifier_type"] = rec["identifier_type"]
	}
	if sec, ok := rec["secret"].(map[string]any); ok && str(sec["otp_secret"]) != "" {
		out["has_otp"] = true
	}
	return out
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
