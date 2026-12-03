package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func goldenDir(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	return filepath.Join(filepath.Dir(file), "..", "..", "testdata", "golden", "p5b")
}

func loadGoldenJSON[T any](t *testing.T, name string, dest *T) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenDir(t), name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, dest); err != nil {
		t.Fatal(err)
	}
}

func TestTypographyGoldens(t *testing.T) {
	var rows []map[string]any
	loadGoldenJSON(t, "typography.json", &rows)
	for _, row := range rows {
		id, _ := row["id"].(string)
		kind, _ := row["kind"].(string)
		t.Run(id, func(t *testing.T) {
			switch kind {
			case "numbered":
				in, _ := row["input"].(string)
				start := int(row["start"].(float64))
				want, _ := row["want"].(string)
				got := addLineNumbers(in, start, maxLineLength)
				if got != want {
					t.Fatalf("got %q want %q", got, want)
				}
			case "char_budget":
				in, _ := row["input"].(string)
				maxc := int(row["max_chars"].(float64))
				want := row["want"].(map[string]any)
				total := 7
				if id == "char_budget_midline" {
					total = 1
				}
				got, meta := applyCharBudget(in, 1, total, maxc)
				if got != want["content"].(string) {
					t.Fatalf("content got %q want %q", got, want["content"])
				}
				if meta["hint"] != want["hint"] || meta["truncated_by"] != want["truncated_by"] {
					t.Fatalf("meta %+v want %+v", meta, want)
				}
				if int(meta["next_offset"].(int)) != int(want["next_offset"].(float64)) {
					t.Fatalf("next %v %v", meta["next_offset"], want["next_offset"])
				}
			case "static":
				if id == "dedup_message" && row["want"].(string) != readDedupStatusMessage {
					t.Fatalf("dedup message drift")
				}
			case "deny":
				// exercised in TestReadDenylistGoldens / live paths
			}
		})
	}
}

func TestRedactGoldens(t *testing.T) {
	var rows []struct {
		ID         string `json:"id"`
		SecretFile bool   `json:"secret_file"`
		Input      string `json:"input"`
		Want       string `json:"want"`
	}
	loadGoldenJSON(t, "redact.json", &rows)
	for _, row := range rows {
		t.Run(row.ID, func(t *testing.T) {
			got := redactSensitiveText(row.Input, row.SecretFile)
			if got != row.Want {
				t.Fatalf("got %q want %q", got, row.Want)
			}
		})
	}
}

func TestExtractGoldens(t *testing.T) {
	var rows []struct {
		ID   string `json:"id"`
		File string `json:"file"`
		Want string `json:"want"`
	}
	loadGoldenJSON(t, "extract.json", &rows)
	root := goldenDir(t)
	for _, row := range rows {
		t.Run(row.ID, func(t *testing.T) {
			path := filepath.Join(root, row.File)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			got, err := extractDocument(path, data)
			if err != nil {
				t.Fatal(err)
			}
			if got != row.Want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, row.Want)
			}
		})
	}
}

func TestReadFileExtractorsViaTool(t *testing.T) {
	env := p5env(t)
	src := filepath.Join(goldenDir(t), "fixtures", "sample.ipynb")
	dst := filepath.Join(env.Cwd, "sample.ipynb")
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
	got := ReadFile(map[string]any{"path": "sample.ipynb"}, env)
	m := asMap(t, got)
	if m["extracted_document"] != true {
		t.Fatalf("expected extracted_document %s", got)
	}
	c, _ := m["content"].(string)
	if !strings.Contains(c, "1|# ── Markdown cell 1 ──") || !strings.Contains(c, "print(1)") {
		t.Fatalf("typography %q", c)
	}
}

func TestReadDenylistAndDedup(t *testing.T) {
	env := p5env(t)
	got := ReadFile(map[string]any{"path": "/dev/zero"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Access denied: /dev/zero is a device or process file") || !strings.Contains(err, "Defense-in-depth") {
		t.Fatalf("devzero %q", err)
	}
	got = ReadFile(map[string]any{"path": `\\?\UNC\host\share\x`}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Windows NT/device namespace prefix") {
		t.Fatalf("nt %q", err)
	}
	envPath := filepath.Join(env.Cwd, ".env")
	if err := os.WriteFile(envPath, []byte("API_KEY=secret-value-not-for-output\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = ReadFile(map[string]any{"path": ".env"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "Access denied: .env is a secret-bearing environment file") {
		t.Fatalf("env %q", err)
	}
	if strings.Contains(got, "secret-value-not-for-output") {
		t.Fatalf("leaked secret")
	}

	// typography + redaction on a normal file, then dedup stub + block
	path := filepath.Join(env.Cwd, "notes.txt")
	if err := os.WriteFile(path, []byte("token = ghp_abcdefghijklmnopqrstuvwxyz0123456789\nplain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	first := ReadFile(map[string]any{"path": "notes.txt"}, env)
	m := asMap(t, first)
	c, _ := m["content"].(string)
	if strings.Contains(c, "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
		t.Fatalf("token leaked: %s", first)
	}
	if !strings.Contains(c, "«redacted:ghp_…»") || !strings.HasPrefix(c, "1|") {
		t.Fatalf("redact typography %q", c)
	}
	// redacted page must not set a write baseline
	over := WriteFile(map[string]any{"path": "notes.txt", "content": "x\n"}, env)
	if asMap(t, over)["stale_write_blocked"] != true {
		t.Fatalf("redacted read blessed overwrite: %s", over)
	}

	stub := ReadFile(map[string]any{"path": "notes.txt"}, env)
	sm := asMap(t, stub)
	if sm["dedup"] != true || sm["status"] != "unchanged" || sm["message"] != readDedupStatusMessage {
		t.Fatalf("stub %s", stub)
	}
	block := ReadFile(map[string]any{"path": "notes.txt"}, env)
	bm := asMap(t, block)
	err, _ = bm["error"].(string)
	if !strings.Contains(err, "BLOCKED: You have called read_file on this exact region 3 times") {
		t.Fatalf("block %s", block)
	}
}

func TestSearchTypographyDensifyAndGuard(t *testing.T) {
	env := p5env(t)
	var b strings.Builder
	for i := 1; i <= 8; i++ {
		b.WriteString(fmtLine(i))
	}
	if err := os.WriteFile(filepath.Join(env.Cwd, "many.go"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got := SearchFiles(map[string]any{"pattern": "hitline", "target": "content"}, env)
	m := asMap(t, got)
	if m["matches_format"] == nil || m["matches_text"] == nil {
		t.Fatalf("expected densify typography %s", got)
	}
	text, _ := m["matches_text"].(string)
	if !strings.Contains(text, "  1: hitline 1") || !strings.Contains(m["matches_format"].(string), "path-grouped") {
		t.Fatalf("densify %s", got)
	}
	if _, ok := m["total_count"]; !ok {
		t.Fatalf("total_count missing %s", got)
	}

	// secret file omitted
	if err := os.WriteFile(filepath.Join(env.Cwd, ".env"), []byte("SECRET=hitline hidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = SearchFiles(map[string]any{"pattern": "hitline hidden", "target": "content"}, env)
	m = asMap(t, got)
	if strings.Contains(got, "hitline hidden") {
		t.Fatalf("secret leaked via search %s", got)
	}

	// repeat search guard
	var last string
	for i := 0; i < 4; i++ {
		last = SearchFiles(map[string]any{"pattern": "unique-xyz-pattern-none", "target": "content"}, env)
	}
	if !strings.Contains(asMap(t, last)["error"].(string), "BLOCKED: You have run this exact search 4 times in a row") {
		t.Fatalf("search block %s", last)
	}
}

func fmtLine(i int) string { return "hitline " + itoa(i) + "\n" }

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var d []byte
	for i > 0 {
		d = append([]byte{byte('0' + i%10)}, d...)
		i /= 10
	}
	return string(d)
}

func TestDirListingTypography(t *testing.T) {
	env := testEnv(t)
	got := ReadFile(map[string]any{"path": "."}, env)
	m := asMap(t, got)
	c, _ := m["content"].(string)
	if !strings.Contains(c, " entries (") || !strings.Contains(c, "size  mtime  name") {
		t.Fatalf("header %q", c)
	}
	if !strings.Contains(c, "sub/") {
		t.Fatalf("dir slash %q", c)
	}
}

func TestCharBudgetHintOnRead(t *testing.T) {
	env := p5env(t)
	// many long lines so the 100k budget is not hit; use a small page? official default cap is 100k.
	// We unit-tested applyCharBudget against goldens; here just check line-limit typography.
	var b strings.Builder
	for i := 0; i < 5; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(env.Cwd, "p.txt"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	got := ReadFile(map[string]any{"path": "p.txt", "offset": 1, "limit": 2}, env)
	m := asMap(t, got)
	if m["truncated"] != true {
		t.Fatalf("want truncated %s", got)
	}
	if m["hint"] != "Use offset=3 to continue reading (showing 1-2 of 5 lines)" {
		t.Fatalf("hint %v", m["hint"])
	}
	if m["content"] != "1|line\n2|line" {
		t.Fatalf("content %q", m["content"])
	}
	got = ReadFile(map[string]any{"path": "p.txt", "offset": 9}, env)
	if !strings.Contains(asMap(t, got)["hint"].(string), "Note: offset 9 is beyond the end of the file (5 lines total). Retry with offset <= 5.") {
		t.Fatalf("eof %s", got)
	}
}
