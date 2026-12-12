package cli

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

// Check both real checksums before fixing the volatile export clock and
// recomputing the corresponding hashes for comparison to the oracle.
func normalizeMarkdown(t *testing.T, body string) string {
	t.Helper()
	marker := regexp.MustCompile("- SHA256 of exported body: `([0-9a-f]{64})`")
	match := marker.FindStringSubmatch(body)
	pending := marker.ReplaceAllString(body, "- SHA256 of exported body: `pending`")
	if match == nil || match[1] != fmt.Sprintf("%x", sha256.Sum256([]byte(pending))) {
		t.Fatal("body SHA256 mismatch")
	}
	clock := regexp.MustCompile("(?m)^exported_at: \"([^\"]+)\"$").FindStringSubmatch(body)
	if clock == nil || !strings.Contains(body, "- Exported at: `"+clock[1]+"`") {
		t.Fatal("missing consistent export clock")
	}
	pending = strings.ReplaceAll(pending, clock[1], "2026-01-02T03:04:05.678000Z")
	return strings.Replace(pending, "`pending`", fmt.Sprintf("`%x`", sha256.Sum256([]byte(pending))), 1)
}

func normalizeManifest(t *testing.T, body string) string {
	t.Helper()
	var out strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		entry, err := pyval.FromJSON([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		m := entry.(*pyval.Map)
		data, err := os.ReadFile(m.M["path"].(string))
		if err != nil || m.M["sha256"] != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatalf("manifest does not match file: %v", err)
		}
		m.Set("sha256", fmt.Sprintf("%x", sha256.Sum256([]byte(normalizeMarkdown(t, string(data))))))
		m.Set("exported_at", 1767323045.678)
		out.WriteString(pyval.JSONDumps(m) + "\n")
	}
	return out.String()
}

func normalizeTranscriptOutput(t *testing.T, s string, ids map[string]string) string {
	t.Helper()
	if strings.HasPrefix(s, "<!DOCTYPE html>") {
		m := regexp.MustCompile(`<script nonce="([a-zA-Z0-9_-]{22})">`).FindStringSubmatch(s)
		if len(m) != 2 || !strings.Contains(s, `script-src 'nonce-`+m[1]+`'`) {
			t.Fatal("missing matching script nonce in CSP")
		}
		s = strings.ReplaceAll(s, m[1], "TESTONLY-NONCE")
		s = regexp.MustCompile(`Generated on \d{4}-\d\d-\d\d \d\d:\d\d:\d\d`).ReplaceAllString(s, "Generated on 2026-01-02 03:04:05")
	}
	if strings.HasPrefix(s, `{"parentUuid":`) {
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		s = strings.ReplaceAll(s, cwd, "/TESTONLY")
		s = regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z`).ReplaceAllString(s, "2026-01-02T03:04:05.678Z")
		s = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`).ReplaceAllStringFunc(s, func(id string) string {
			if ids[id] == "" {
				ids[id] = fmt.Sprintf("00000000-0000-0000-0000-%012x", len(ids)+1)
			}
			return ids[id]
		})
	}
	return s
}

// Recorded with testdata/store/record_session_exports.py using a copy of
// sessions_fixture.db. Only time, UUIDs, cwd and CSP nonce are volatile.
func TestSessionsTranscriptExportsMatchOfficial(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/sessions_transcripts.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		CLI []struct {
			Argv   []string
			Code   int
			Stdout string
			Files  map[string]string
		}
	}
	if err = json.Unmarshal(data, &golden); err != nil || len(golden.CLI) == 0 {
		t.Fatalf("fixture: %v", err)
	}
	dir := fixtureHome(t)
	path := filepath.Join(dir, "state.db")
	seed, err := os.ReadFile("../../testdata/store/sessions_export_seed.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(string(seed))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, cc := range golden.CLI {
		t.Run(strings.Join(cc.Argv, " "), func(t *testing.T) {
			t.Chdir(t.TempDir())
			ids := map[string]string{}
			code, so, se := run(cc.Argv...)
			if code != cc.Code || se != "" || normalizeTranscriptOutput(t, so, ids) != cc.Stdout {
				t.Fatalf("code=%d stderr=%q stdout=%q want=%q", code, se, so, cc.Stdout)
			}
			found := 0
			err := filepath.WalkDir(".", func(p string, d os.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				content, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				body := normalizeTranscriptOutput(t, string(content), ids)
				switch {
				case filepath.Base(p) == "manifest.jsonl":
					body = normalizeManifest(t, body)
				case filepath.Ext(p) == ".md" || filepath.Ext(p) == ".qmd":
					body = normalizeMarkdown(t, body)
				}
				got := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
				if got != cc.Files[p] {
					t.Errorf("%s hash=%s want=%s", p, got, cc.Files[p])
				}
				found++
				return nil
			})
			if err != nil || found != len(cc.Files) {
				t.Errorf("%d files want %d, %v", found, len(cc.Files), err)
			}
		})
	}
	after, err := os.ReadFile(path)
	if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
		t.Errorf("export modified state.db: %v", err)
	}
}

func TestSessionsExportJSONLLimitAndRedaction(t *testing.T) {
	home := fixtureHome(t)
	db, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(`UPDATE sessions SET ended_at = last_activity_at, title = 'DB_PASSWORD=TESTONLY-example-credential'
	    WHERE id = 'sess-alpha';
	    UPDATE messages SET active = 0, compacted = 1, _compressed_summary = 1 WHERE id = 1;`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	setLimit := func(n int) {
		t.Helper()
		err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(fmt.Sprintf("sessions:\n  max_export_messages: %d\n", n)), 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	setLimit(1)
	path := filepath.Join(home, "out.jsonl")
	for _, selector := range [][]string{{"--session-id", "sess-alp"}, {"--source", "cli"}, {}} {
		code, so, se := run(append([]string{"sessions", "export", path}, selector...)...)
		if code != 1 || se != "" || !strings.HasPrefix(so, "Error: Session 'sess-alpha' has more than 1 exportable messages;") {
			t.Fatalf("selector %q: code=%d stderr=%q stdout=%q", selector, code, se, so)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("over-limit export wrote a partial backup")
		}
	}
	code, _, se := run("sessions", "export", "-", "--session-id", "sess-alp", "--only", "user-prompts")
	if code != 0 || se != "" {
		t.Fatalf("message limit affected prompt view: code=%d stderr=%q", code, se)
	}
	setLimit(0)
	code, so, se := run("sessions", "export", "-", "--session-id", "sess-alp", "--redact")
	if code != 0 || se != "" || strings.Contains(so, "TESTONLY-example-credential") {
		t.Fatalf("disabled limit or redaction: code=%d stderr=%q stdout=%q", code, se, so)
	}
	var snapshot struct {
		Messages []struct {
			Active    int
			Compacted int
			Summary   bool `json:"_compressed_summary"`
		}
	}
	if err := json.Unmarshal([]byte(so), &snapshot); err != nil || len(snapshot.Messages) != 2 {
		t.Fatalf("want two stored messages: %v, %s", err, so)
	}
	if first := snapshot.Messages[0]; first.Active != 0 || first.Compacted != 1 || !first.Summary {
		t.Fatalf("lost visibility flags: %#v", first)
	}
}

func TestSessionsTraceUploadLoopback(t *testing.T) {
	home := fixtureHome(t)
	h := httpxtest.New(t)
	t.Setenv("HF_ENDPOINT", h.URL)
	for _, key := range []string{"HF_TOKEN", "HUGGINGFACE_HUB_TOKEN", "HUGGING_FACE_HUB_TOKEN", "HUGGINGFACE_TOKEN"} {
		t.Setenv(key, "")
	}
	args := []string{"sessions", "export", "--format", "trace", "--session-id", "sess-alp", "--upload"}
	if code, out, se := run(args...); code != 0 || out != noTraceToken+"\n" || se != "" || len(h.Requests()) != 0 {
		t.Fatalf("%d, %q, %q", code, out, se)
	}
	db, err := store.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	const secret = "TESTONLY-example-credential"
	_, err = db.SQL.Exec("UPDATE messages SET content=? WHERE id=1", "DB_PASSWORD="+secret)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	base := "/api/datasets/alice/hermes-traces"
	const remote = "sessions/sess-alpha.jsonl"
	h.Handle("GET", "/api/whoami-v2", httpxtest.JSON(200, map[string]string{"name": "alice"}))
	h.Handle("POST", "/api/repos/create", httpxtest.Status(201), httpxtest.Status(409))
	h.Handle("POST", base+"/preupload/main", httpxtest.JSON(200, map[string]any{"files": []any{map[string]any{"path": remote, "uploadMode": "regular", "shouldIgnore": false}}}))
	h.Handle("POST", base+"/commit/main", httpxtest.Status(200))
	t.Setenv("HUGGING_FACE_HUB_TOKEN", "TESTONLY-Hub")
	for i, visibility := range []string{"private", "public"} {
		argv := args
		if i == 1 {
			argv = append(argv, "--public", "--no-redact")
		}
		code, out, se := run(argv...)
		if code != 0 || se != "" || !strings.Contains(out, "alice/hermes-traces/blob/main/"+remote) {
			t.Fatalf("%d, %q, %q", code, out, se)
		}
		calls := h.Requests()[i*4:]
		if len(calls) != 4 {
			t.Fatalf("%d requests", len(calls))
		}
		for _, call := range calls {
			if call.Header.Get("Authorization") != "Bearer TESTONLY-Hub" {
				t.Fatal("missing authentication")
			}
		}
		var repo map[string]string
		if err := calls[1].JSON(&repo); err != nil || repo["visibility"] != visibility || repo["type"] != "dataset" || repo["organization"] != "alice" || repo["name"] != "hermes-traces" {
			t.Fatalf("create: %v err=%v", repo, err)
		}
		lines := strings.Split(strings.TrimSpace(string(calls[3].Body)), "\n")
		if len(lines) != 2 || calls[3].Header.Get("Content-Type") != "application/x-ndjson" {
			t.Fatal("invalid commit payload")
		}
		var file struct {
			Key   string
			Value struct{ Path, Content string }
		}
		if err = json.Unmarshal([]byte(lines[1]), &file); err != nil || file.Key != "file" || file.Value.Path != remote {
			t.Fatal("invalid file commit")
		}
		bytes, err := base64.StdEncoding.DecodeString(file.Value.Content)
		if err != nil || strings.Contains(string(bytes), secret) != (i == 1) || !strings.Contains(string(bytes), `"sessionId": "sess-alpha"`) {
			t.Fatal("incorrect trace/redaction")
		}
	}
}

func TestSessionsTraceLFSMultipart(t *testing.T) {
	h := httpxtest.New(t)
	const body = "firstsecond"
	oid := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
	h.Handle("GET", "/api/whoami-v2", httpxtest.JSON(200, map[string]string{"name": "alice"}))
	h.Handle("POST", "/api/repos/create", httpxtest.Status(200))
	h.Handle("POST", "/api/datasets/alice/hermes-traces/preupload/main", httpxtest.JSON(200, map[string]any{"files": []any{map[string]any{"path": "sessions/test.jsonl", "uploadMode": "lfs"}}}))
	h.Handle("POST", "/datasets/alice/hermes-traces.git/info/lfs/objects/batch", httpxtest.JSON(200, map[string]any{"objects": []any{map[string]any{
		"oid": oid, "actions": map[string]any{"upload": map[string]any{
			"href": h.URL + "/complete", "header": map[string]string{"chunk_size": "6", "1": h.URL + "/part-1", "2": h.URL + "/part-2"},
		}, "verify": map[string]string{"href": h.URL + "/verify"}},
	}}}))
	put := func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		w.Header().Set("ETag", "part-tag")
	}
	h.Handle("PUT", "/part-1", put)
	h.Handle("PUT", "/part-2", put)
	h.Handle("POST", "/complete", httpxtest.Status(200))
	h.Handle("POST", "/verify", httpxtest.Status(200))
	h.Handle("POST", "/api/datasets/alice/hermes-traces/commit/main", httpxtest.Status(200))
	out := postTrace(h.URL, "TESTONLY-LFS", "test", body, false)
	if !strings.HasPrefix(out, "Uploaded ->") {
		t.Fatal(out)
	}
	calls := h.Requests()
	if len(calls) != 9 || string(calls[4].Body)+string(calls[5].Body) != body || !strings.Contains(string(calls[8].Body), oid) || !strings.Contains(string(calls[8].Body), "lfsFile") {
		t.Fatalf("unexpected LFS flow with %d calls", len(calls))
	}
}
