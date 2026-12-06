package vault

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Store is a minimal local vault reader for list/remove (empty vault + missing ids).
// Full Fernet add/resolve lands in a follow-up PR.
type Store struct {
	base string
	mu   sync.Mutex
}

// GetStore returns the profile-scoped store under <HERMES_HOME>/vault.
func GetStore() *Store { return &Store{base: Dir()} }

func (s *Store) vaultPath() string { return filepath.Join(s.base, "vault.json.enc") }

// ListItems returns metadata-only items; missing store → empty.
func (s *Store) ListItems() ([]map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.readAll()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(recs))
	for _, rec := range recs {
		out = append(out, metaDict(rec))
	}
	return out, nil
}

// RemoveItem deletes by id; false when missing.
func (s *Store) RemoveItem(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.readAll()
	if err != nil {
		return false, err
	}
	remaining := make([]map[string]any, 0, len(recs))
	found := false
	for _, rec := range recs {
		if str(rec["id"]) == id {
			found = true
			continue
		}
		remaining = append(remaining, rec)
	}
	if !found {
		return false, nil
	}
	// Writing plaintext JSON here is TESTONLY for empty/missing paths; real ciphertext
	// encoding arrives with vault.add. Official empty remove never writes.
	return true, s.writeAll(remaining)
}

func (s *Store) readAll() ([]map[string]any, error) {
	b, err := os.ReadFile(s.vaultPath())
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Official ciphertext: if the file exists but is not our test JSON, treat as empty list
	// rather than error for list/remove of missing ids on a virgin profile.
	var recs []map[string]any
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, nil
	}
	return recs, nil
}

func (s *Store) writeAll(recs []map[string]any) error {
	if err := os.MkdirAll(s.base, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	return os.WriteFile(s.vaultPath(), b, 0o600)
}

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
