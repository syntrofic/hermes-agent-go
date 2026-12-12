package pairing

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyjsonfile"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func seedPending(t *testing.T, s *Store, platform, id, code, uid string) {
	t.Helper()
	salt := []byte("0123456789abcdef")
	e := pyval.NewMap()
	e.Set("hash", hashCode(code, salt))
	e.Set("salt", "30313233343536373839616263646566")
	e.Set("user_id", uid)
	e.Set("user_name", "")
	e.Set("created_at", now())
	m := LoadJSON(s.pendingPath(platform))
	m.Set(id, e)
	if err := SaveJSON(s.pendingPath(platform), m); err != nil {
		t.Fatal(err)
	}
}

// Ported from tests/gateway/test_pairing.py: spaced codes, lid-mapping aliases on revoke.
func TestApproveCodeStripsInnerWhitespace(t *testing.T) {
	t.Setenv("HERMES_HOME", t.TempDir())
	s, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	seedPending(t, s, "telegram", "aaaaaaaaaaaaaaaa", "ABCD2345", "1")
	r, err := s.ApproveCode("telegram", "ab cd 23\t45")
	if err != nil || r == nil {
		t.Fatalf("approve: %v %v", r, err)
	}
	if fi, _ := os.Stat(s.approvedPath("telegram")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestRevokeFollowsWhatsAppLidMapping(t *testing.T) {
	h := t.TempDir()
	t.Setenv("HERMES_HOME", h)
	sess := filepath.Join(h, "platforms", "whatsapp", "session")
	os.MkdirAll(sess, 0o755)
	os.WriteFile(filepath.Join(sess, "lid-mapping-6012.json"), []byte(`"99887766@lid"`), 0o644)
	s, _ := Open()
	seedPending(t, s, "whatsapp", "bbbbbbbbbbbbbbbb", "WHAT2345", "+6012")
	if r, _ := s.ApproveCode("whatsapp", "WHAT2345"); r == nil {
		t.Fatal("approve failed")
	}
	ok, err := s.Revoke("whatsapp", "99887766@lid")
	if err != nil || !ok {
		t.Fatalf("revoke via lid alias: %v %v", ok, err)
	}
	if n := len(LoadJSON(s.approvedPath("whatsapp")).Keys); n != 0 {
		t.Fatalf("approved left: %d", n)
	}
}

func TestDumpIndent2MatchesPython(t *testing.T) {
	m := pyval.NewMap()
	in := pyval.NewMap()
	in.Set("user_name", "é")
	in.Set("approved_at", 1.5)
	m.Set("1", in)
	m.Set("e", pyval.NewMap())
	want := "{\n  \"1\": {\n    \"user_name\": \"é\",\n    \"approved_at\": 1.5\n  },\n  \"e\": {}\n}"
	if got := pyjsonfile.DumpIndent2(m); got != want {
		t.Fatalf("%q", got)
	}
}
