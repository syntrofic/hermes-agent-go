package skills

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestGitHubSourceFetchContentsAPI(t *testing.T) {
	s := httpxtest.New(t)
	skillMD := "---\nname: ghost\ndescription: TESTONLY ghost skill\n---\n\n# Ghost\n"
	treeSHA := "abc123deadbeef"
	s.Handle("GET", "/repos/TESTONLY/demo-repo", httpxtest.JSON(200, map[string]any{
		"default_branch": "main", "full_name": "TESTONLY/demo-repo",
	}))
	s.Handle("GET", "/repos/TESTONLY/demo-repo/git/trees/main", func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if r.URL.Query().Get("recursive") != "1" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sha": treeSHA, "truncated": false,
			"tree": []map[string]any{
				{"path": "skills/ghost/SKILL.md", "mode": "100644", "type": "blob"},
				{"path": "skills/ghost/references/note.md", "mode": "100644", "type": "blob"},
			},
		})
	})
	s.Handle("GET", "/repos/TESTONLY/demo-repo/contents/skills/ghost/SKILL.md", func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if r.Header.Get("Authorization") != "token TESTONLY-pat" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.github.v3.raw")
		_, _ = w.Write([]byte(skillMD))
	})
	s.Handle("GET", "/repos/TESTONLY/demo-repo/contents/skills/ghost/references/note.md", httpxtest.Text(200, "# note\n"))

	t.Setenv("HERMES_GITHUB_API_BASE", s.URL)
	t.Setenv("GITHUB_TOKEN", "TESTONLY-pat")
	t.Setenv("GH_TOKEN", "")

	b := GitHubSource{}.Fetch("TESTONLY/demo-repo/skills/ghost")
	if b == nil {
		t.Fatal("Fetch nil")
	}
	if b.Name != "ghost" || b.Source != "github" || b.TrustLevel != "community" {
		t.Fatalf("meta %+v", b)
	}
	if b.Files["SKILL.md"] != skillMD {
		t.Fatalf("SKILL.md %q", b.Files["SKILL.md"])
	}
	if b.Files["references/note.md"] != "# note\n" {
		t.Fatalf("support file %q", b.Files["references/note.md"])
	}
	if b.Metadata["source_revision"] != treeSHA {
		t.Fatalf("revision %#v", b.Metadata)
	}
	// Auth header was sent (checked in handler). Never log token.
	for _, req := range s.Requests() {
		if auth := req.Header.Get("Authorization"); strings.Contains(auth, "TESTONLY-pat") && !strings.HasPrefix(auth, "token ") {
			t.Fatalf("unexpected auth form %q", auth)
		}
	}
}

func TestGitHubPublishForkBranchUploadPR(t *testing.T) {
	s := httpxtest.New(t)
	var uploaded bool
	s.Handle("POST", "/repos/TESTONLY/skills/forks", httpxtest.JSON(202, map[string]any{
		"full_name": "tester/skills",
	}))
	s.Handle("GET", "/repos/TESTONLY/skills", httpxtest.JSON(200, map[string]any{
		"default_branch": "main",
	}))
	s.Handle("GET", "/repos/tester/skills/git/refs/heads/main", httpxtest.JSON(200, map[string]any{
		"object": map[string]any{"sha": "baseSHA001"},
	}))
	s.Handle("POST", "/repos/tester/skills/git/refs", httpxtest.JSON(201, map[string]any{"ref": "refs/heads/add-skill-okpub"}))
	s.Handle("PUT", "/repos/tester/skills/contents/skills/okpub/SKILL.md", func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		uploaded = true
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["branch"] != "add-skill-okpub" {
			t.Errorf("branch %#v", body["branch"])
		}
		raw, _ := base64.StdEncoding.DecodeString(body["content"].(string))
		if !strings.Contains(string(raw), "okpub") {
			t.Errorf("content %q", raw)
		}
		if r.Header.Get("Authorization") != "token TESTONLY-pat" {
			w.WriteHeader(401)
			return
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{"content": map[string]any{"path": "skills/okpub/SKILL.md"}})
	})
	s.Handle("POST", "/repos/TESTONLY/skills/pulls", func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["head"] != "tester:add-skill-okpub" || body["base"] != "main" {
			t.Errorf("pr body %#v", body)
		}
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"html_url": "https://github.com/TESTONLY/skills/pull/1",
		})
	})

	dir := t.TempDir()
	skillDir := filepath.Join(dir, "okpub")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: okpub\ndescription: TESTONLY publishable\n---\n\n# Ok\n"
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HERMES_GITHUB_API_BASE", s.URL)
	t.Setenv("GITHUB_TOKEN", "TESTONLY-pat")
	t.Setenv("GH_TOKEN", "")

	ok, msg := GitHubPublish(skillDir, "okpub", "TESTONLY/skills")
	if !ok {
		t.Fatalf("publish failed: %s", msg)
	}
	if !uploaded {
		t.Fatal("SKILL.md not uploaded")
	}
	if msg != "PR created: https://github.com/TESTONLY/skills/pull/1" {
		t.Fatalf("msg %q", msg)
	}
}

func TestGitHubPublishForkForbidden(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("POST", "/repos/TESTONLY/skills/forks", httpxtest.Status(403))
	t.Setenv("HERMES_GITHUB_API_BASE", s.URL)
	t.Setenv("GITHUB_TOKEN", "TESTONLY-pat")
	ok, msg := GitHubPublish(t.TempDir(), "x", "TESTONLY/skills")
	if ok || !strings.Contains(msg, "lacks permission to fork") {
		t.Fatalf("got ok=%v msg=%q", ok, msg)
	}
}
