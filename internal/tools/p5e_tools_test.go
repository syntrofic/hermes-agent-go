package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validSkillMD(name, desc, body string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n" + body + "\n"
}

func TestSkillManageIdentifierAndPathGuards(t *testing.T) {
	env := p5env(t)
	got := SkillManage(map[string]any{"action": "create", "name": "Bad Name", "content": validSkillMD("bad", "Use when testing.", "Body.")}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Invalid skill name 'Bad Name'.") {
		t.Fatalf("name typography: %s", got)
	}
	if !strings.Contains(got, "Must start with a letter or digit.") {
		t.Fatalf("name rule: %s", got)
	}
	got = SkillManage(map[string]any{"action": "create", "name": strings.Repeat("a", 65), "content": validSkillMD("a", "Use when testing.", "Body.")}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Skill name exceeds 64 characters.") {
		t.Fatalf("length typography: %s", got)
	}
	got = SkillManage(map[string]any{"operations": []any{}}, env)
	if asMap(t, got)["error"] != "operations must be a non-empty array." {
		t.Fatalf("empty ops: %s", got)
	}

	// path fences do not require the skill to exist
	if msg := validateSkillFilePath("references/../../../etc/passwd"); msg != "Path traversal ('..') is not allowed." {
		t.Fatalf("traversal: %q", msg)
	}
	if msg := validateSkillFilePath("../SKILL.md"); msg != "Path traversal ('..') is not allowed." {
		t.Fatalf("skill.md traversal: %q", msg)
	}
	if msg := validateSkillFilePath("README.md"); !strings.HasPrefix(msg, "File must be under one of:") {
		t.Fatalf("allowed subdirs typography: %q", msg)
	}
	if msg := validateSkillFilePath("references"); msg != "Provide a file path, not just a directory. Example: 'references/myfile.md'" {
		t.Fatalf("dir only: %q", msg)
	}
	for _, ok := range []string{"references/api.md", "templates/config.yaml", "scripts/train.py", "assets/image.png", "SKILL.md"} {
		if msg := validateSkillFilePath(ok); msg != "" {
			t.Fatalf("allowed %s: %q", ok, msg)
		}
	}
}

func TestSkillManageCreateFrontmatterAndCRUD(t *testing.T) {
	env := p5env(t)
	// no frontmatter
	got := SkillManage(map[string]any{
		"action": "create", "name": "demo-skill", "content": "just a body",
	}, env)
	if asMap(t, got)["error"] != "SKILL.md must start with YAML frontmatter (---). See existing skills for format." {
		t.Fatalf("frontmatter typography: %s", got)
	}
	// unclosed
	got = SkillManage(map[string]any{
		"action": "create", "name": "demo-skill", "content": "---\nname: demo-skill\ndescription: Use when testing.\n",
	}, env)
	if asMap(t, got)["error"] != "SKILL.md frontmatter is not closed. Ensure you have a closing '---' line." {
		t.Fatalf("unclosed: %s", got)
	}
	// missing description
	got = SkillManage(map[string]any{
		"action": "create", "name": "demo-skill",
		"content": "---\nname: demo-skill\n---\n\nBody.\n",
	}, env)
	if asMap(t, got)["error"] != "Frontmatter must include 'description' field." {
		t.Fatalf("desc field: %s", got)
	}
	// empty body
	got = SkillManage(map[string]any{
		"action": "create", "name": "demo-skill",
		"content": "---\nname: demo-skill\ndescription: Use when testing.\n---\n\n",
	}, env)
	if asMap(t, got)["error"] != "SKILL.md must have content after the frontmatter (instructions, procedures, etc.)." {
		t.Fatalf("empty body: %s", got)
	}
	// description budget 60
	longDesc := "Use when the user asks a very long trigger that overflows the sixty character skill index budget."
	if len(longDesc) <= 60 {
		t.Fatalf("fixture should exceed 60, got %d", len(longDesc))
	}
	got = SkillManage(map[string]any{
		"action": "create", "name": "demo-skill",
		"content": validSkillMD("demo-skill", longDesc, "Body instructions."),
	}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "a skill description must fit the 60-char skill index") {
		t.Fatalf("desc budget: %s", got)
	}

	desc := "Use when testing skill_manage."
	if len(desc) > 60 {
		t.Fatalf("ok desc too long: %d", len(desc))
	}
	got = SkillManage(map[string]any{
		"action":  "create",
		"name":    "demo-skill",
		"content": validSkillMD("demo-skill", desc, "Remember to use TESTONLY fixtures only."),
	}, env)
	m := asMap(t, got)
	if m["success"] != true || m["message"] != "Skill 'demo-skill' created." {
		t.Fatalf("create: %s", got)
	}
	if m["path"] != "demo-skill" {
		t.Fatalf("path typography: %v", m["path"])
	}
	md := filepath.Join(env.HermesHome, "skills", "demo-skill", "SKILL.md")
	if _, err := os.Stat(md); err != nil {
		t.Fatalf("SKILL.md missing: %v", err)
	}

	got = SkillManage(map[string]any{
		"action": "create", "name": "demo-skill", "content": validSkillMD("demo-skill", desc, "Other."),
	}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "A skill named 'demo-skill' already exists") {
		t.Fatalf("exists typography: %s", got)
	}

	got = SkillManage(map[string]any{
		"action": "write_file", "name": "demo-skill",
		"file_path": "references/api.md", "file_content": "# API\n\nTESTONLY notes.\n",
	}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("write_file: %s", got)
	}
	if !strings.Contains(asMap(t, got)["message"].(string), "File 'references/api.md' written to skill 'demo-skill'.") {
		t.Fatalf("write typography: %s", got)
	}

	got = SkillManage(map[string]any{
		"action": "write_file", "name": "demo-skill",
		"file_path": "../outside.md", "file_content": "nope",
	}, env)
	if asMap(t, got)["error"] != "Path traversal ('..') is not allowed." {
		t.Fatalf("write traversal: %s", got)
	}

	got = SkillManage(map[string]any{
		"action": "patch", "name": "demo-skill",
		"old_string": "TESTONLY fixtures only", "new_string": "TESTONLY values only",
	}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("patch: %s", got)
	}
	raw, _ := os.ReadFile(md)
	if !strings.Contains(string(raw), "TESTONLY values only") {
		t.Fatalf("patched body: %s", raw)
	}

	got = SkillManage(map[string]any{
		"action": "remove_file", "name": "demo-skill", "file_path": "references/missing.md",
	}, env)
	if asMap(t, got)["error"] != "File 'references/missing.md' not found in skill 'demo-skill'." {
		t.Fatalf("remove missing: %s", got)
	}

	got = SkillManage(map[string]any{
		"action": "remove_file", "name": "demo-skill", "file_path": "references/api.md",
	}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("remove: %s", got)
	}

	got = SkillManage(map[string]any{"action": "delete", "name": "no-such-skill"}, env)
	want := "Skill 'no-such-skill' not found in active profile 'default'. Use skills_list() to see available skills."
	if asMap(t, got)["error"] != want {
		t.Fatalf("not found typography: %s", got)
	}

	got = SkillManage(map[string]any{"action": "delete", "name": "hermes-agent"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "is essential to Hermes") {
		t.Fatalf("essential typography: %s", got)
	}

	got = SkillManage(map[string]any{"action": "delete", "name": "demo-skill"}, env)
	if asMap(t, got)["message"] != "Skill 'demo-skill' deleted." {
		t.Fatalf("delete typography: %s", got)
	}
	if _, err := os.Stat(filepath.Dir(md)); !os.IsNotExist(err) {
		t.Fatalf("skill dir should be gone")
	}
}

func TestSkillManageAtomicBatchAndDeleteSole(t *testing.T) {
	env := p5env(t)
	got := SkillManage(map[string]any{"operations": []any{
		map[string]any{"action": "create", "name": "one-skill", "content": validSkillMD("one-skill", "Use when batching.", "Keep this.")},
		map[string]any{"action": "delete", "name": "one-skill"},
	}}, env)
	if asMap(t, got)["error"] != "delete must be the SOLE op in its call — it doesn't compose with other ops' rollback." {
		t.Fatalf("delete sole: %s", got)
	}

	got = SkillManage(map[string]any{"operations": []any{
		map[string]any{"action": "create", "name": "one-skill", "content": validSkillMD("one-skill", "Use when batching.", "Keep this entry.")},
		map[string]any{"action": "write_file", "name": "one-skill", "file_path": "references/a.md", "file_content": "A"},
		map[string]any{"action": "write_file", "name": "one-skill", "file_path": "../x.md", "file_content": "nope"},
	}}, env)
	if asMap(t, got)["success"] == true {
		t.Fatalf("batch should fail: %s", got)
	}
	if !strings.Contains(asMap(t, got)["error"].(string), "operations[2]") {
		t.Fatalf("failed op index: %s", got)
	}
	// rollback: skill should not remain
	if _, err := os.Stat(filepath.Join(env.HermesHome, "skills", "one-skill", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("create should have rolled back")
	}

	got = SkillManage(map[string]any{"operations": []any{
		map[string]any{"action": "create", "name": "one-skill", "content": validSkillMD("one-skill", "Use when batching.", "Keep this entry.")},
		map[string]any{"action": "write_file", "name": "one-skill", "file_path": "references/a.md", "file_content": "A"},
	}}, env)
	m := asMap(t, got)
	if m["success"] != true || m["operations_applied"] != float64(2) {
		t.Fatalf("batch success: %s", got)
	}
}

func TestSkillManagePluginNameUnimplemented(t *testing.T) {
	env := p5env(t)
	got := SkillManage(map[string]any{
		"action": "create", "name": "demo:skill",
		"content": validSkillMD("demo-skill", "Use when testing.", "Body."),
	}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Plugin-qualified skill names") {
		t.Fatalf("plugin typography: %s", got)
	}
}

func TestWebSearchOfficialErrorsAndMock(t *testing.T) {
	env := p5env(t)
	got := WebSearch(map[string]any{}, env)
	if asMap(t, got)["error"] != webSearchEmptyQuery || asMap(t, got)["success"] != false {
		t.Fatalf("empty typography: %s", got)
	}
	got = WebSearch(map[string]any{"query": "   "}, env)
	if asMap(t, got)["error"] != webSearchEmptyQuery {
		t.Fatalf("whitespace query: %s", got)
	}
	got = WebSearch(map[string]any{"query": "golang channels"}, env)
	m := asMap(t, got)
	if m["success"] != false || m["error"] != webNoSearchProvider {
		t.Fatalf("no provider typography: %s", got)
	}

	t.Cleanup(func() { webSearchHook = nil })
	var gotLimit int
	webSearchHook = func(query string, limit int) map[string]any {
		gotLimit = limit
		return map[string]any{
			"success": true,
			"data": map[string]any{
				"web": []any{
					map[string]any{"title": "Mock", "url": "https://example.com/q", "description": query, "position": 1},
				},
			},
		}
	}
	got = WebSearch(map[string]any{"query": "golang channels", "limit": 0}, env)
	if asMap(t, got)["success"] != true {
		t.Fatalf("mock search: %s", got)
	}
	if gotLimit != 1 {
		t.Fatalf("limit clamp low: %d", gotLimit)
	}
	WebSearch(map[string]any{"query": "golang channels", "limit": 500}, env)
	if gotLimit != 100 {
		t.Fatalf("limit clamp high: %d", gotLimit)
	}
	// hook must not run until query is valid
	called := false
	webSearchHook = func(string, int) map[string]any { called = true; return map[string]any{"success": true} }
	WebSearch(map[string]any{"query": ""}, env)
	if called {
		t.Fatalf("hook ran on empty query")
	}
}

func TestWebExtractURLPolicyAndMock(t *testing.T) {
	env := p5env(t)
	t.Cleanup(func() { webExtractHook = nil })
	called := false
	webExtractHook = func(urls []string, charLimit int) []map[string]any {
		called = true
		t.Fatalf("hook must not run for blocked URLs, got %v", urls)
		return nil
	}

	// secret in URL: obviously fake token that still matches official prefix detector
	got := WebExtract(map[string]any{"urls": []any{"https://example.com/?q=xoxb-TESTONLY-FAKE-TOKEN"}}, env)
	if called {
		t.Fatalf("secret URL must be refused before hook")
	}
	m := asMap(t, got)
	if m["success"] != false || m["error"] != webSecretURLError {
		t.Fatalf("secret typography: %s", got)
	}
	if strings.Contains(got, "xoxb-TESTONLY-FAKE-TOKEN") {
		// official error does not echo the secret; keep it that way
		t.Fatalf("secret leaked in error body")
	}

	// private / loopback / metadata / non-http: per-entry SSRF, no hook
	blocked := []string{
		"http://127.0.0.1/",
		"http://10.0.0.1/admin",
		"http://192.168.1.1/",
		"http://169.254.169.254/latest/meta-data",
		"http://localhost/",
		"file:///etc/passwd",
		"ftp://example.com/file",
		"http://metadata.google.internal/",
	}
	for _, u := range blocked {
		called = false
		got = WebExtract(map[string]any{"urls": []any{u}}, env)
		if called {
			t.Fatalf("hook ran for blocked %s", u)
		}
		results, _ := asMap(t, got)["results"].([]any)
		if len(results) != 1 {
			// file/ftp may fail scheme and still be a per-entry block (or invalid)
			if asMap(t, got)["error"] == webEmptyExtract {
				t.Fatalf("should be a per-entry block for %s: %s", u, got)
			}
			row, _ := results[0].(map[string]any)
			err, _ := row["error"].(string)
			if err != webSSRFError && !strings.Contains(err, "private or internal") && !strings.Contains(strings.ToLower(err), "blocked") {
				// non-http: isSafeURL false -> SSRF typography (same official private/internal or scheme-blocked message)
				if err != webSSRFError {
					t.Fatalf("block typography for %s: %s", u, got)
				}
			}
			continue
		}
		row, _ := results[0].(map[string]any)
		if row["error"] != webSSRFError {
			t.Fatalf("SSRF typography for %s: %s", u, got)
		}
		if row["content"] != "" {
			t.Fatalf("blocked entry leaked content for %s", u)
		}
	}

	// invalid item typography
	got = WebExtract(map[string]any{"urls": []any{123}}, env)
	results, _ := asMap(t, got)["results"].([]any)
	row, _ := results[0].(map[string]any)
	if row["error"] != "Invalid URL item at index 0: expected a URL string or an object with a string 'url' or 'href' field" {
		t.Fatalf("invalid item: %s", got)
	}

	// userinfo is ambiguous / blocked (credentials in URL)
	got = WebExtract(map[string]any{"urls": []any{"https://user:pass@1.1.1.1/"}}, env)
	results, _ = asMap(t, got)["results"].([]any)
	row, _ = results[0].(map[string]any)
	if row["error"] != webSSRFError {
		t.Fatalf("userinfo: %s", got)
	}

	// empty urls: official inaccessible typography, no hook
	got = WebExtract(map[string]any{"urls": []any{}}, env)
	if asMap(t, got)["error"] != webEmptyExtract {
		t.Fatalf("empty urls: %s", got)
	}

	// allowed public literal IP: hook only, no real dial
	webExtractHook = func(urls []string, charLimit int) []map[string]any {
		called = true
		if len(urls) != 1 || urls[0] != "https://1.1.1.1/test-page" {
			t.Fatalf("unexpected fetch list: %v", urls)
		}
		if charLimit != 2000 {
			t.Fatalf("char_limit clamp: %d", charLimit)
		}
		return []map[string]any{{
			"url": urls[0], "title": "Mock page", "content": "hello from mock", "error": nil,
		}}
	}
	called = false
	got = WebExtract(map[string]any{"urls": []any{"https://1.1.1.1/test-page"}, "char_limit": 100}, env)
	if !called {
		t.Fatalf("hook should run for allowed public URL")
	}
	results, _ = asMap(t, got)["results"].([]any)
	row, _ = results[0].(map[string]any)
	if row["content"] != "hello from mock" || row["title"] != "Mock page" {
		t.Fatalf("mock extract: %s", got)
	}

	// dict url/href form, no provider when hook cleared
	webExtractHook = nil
	got = WebExtract(map[string]any{"urls": []any{map[string]any{"url": "https://1.1.1.1/from-registry"}}}, env)
	if asMap(t, got)["success"] != false || asMap(t, got)["error"] != webNoExtractProvider {
		t.Fatalf("no extract provider typography: %s", got)
	}
}

func TestIsSafeURLPolicy(t *testing.T) {
	allow := []string{"https://1.1.1.1/", "http://8.8.8.8/docs"}
	for _, u := range allow {
		if !isSafeURL(u) {
			t.Fatalf("should allow %s", u)
		}
	}
	deny := []string{
		"http://127.0.0.1/", "http://[::1]/", "http://10.1.2.3/", "http://192.168.0.5/",
		"http://172.16.0.1/", "http://169.254.169.254/", "http://100.64.0.1/",
		"file:///tmp/x", "ftp://1.1.1.1/", "https://user:pass@1.1.1.1/",
		"http://metadata.google.internal/", "http://localhost/",
	}
	for _, u := range deny {
		if isSafeURL(u) {
			t.Fatalf("should deny %s", u)
		}
	}
}

func TestDispatchP5eTools(t *testing.T) {
	env := p5env(t)
	for _, name := range []string{"skill_manage", "web_search", "web_extract"} {
		got := Dispatch(name, `{}`, env)
		if strings.Contains(got, "is not implemented yet") {
			t.Fatalf("%s still unimplemented: %s", name, got)
		}
	}
	for _, name := range []string{"browser_exec", "delegate_task", "execute_code", "vision_analyze"} {
		got := Dispatch(name, `{}`, env)
		if !strings.Contains(got, "is not implemented yet") {
			t.Fatalf("%s should remain unimplemented, got %s", name, got)
		}
	}
}
