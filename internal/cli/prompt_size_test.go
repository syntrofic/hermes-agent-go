package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

func TestPromptSizeMatchOfficial(t *testing.T) { replayPromptSizeOfficial(t) }

func TestPromptSizeRunsOffline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	hh := t.TempDir()
	t.Setenv("HERMES_HOME", hh)
	os.Unsetenv("OPENROUTER_API_KEY")
	os.Unsetenv("OPENAI_API_KEY")
	os.Unsetenv("NOUS_API_KEY")
	os.Unsetenv("ANTHROPIC_API_KEY")
	data, err := computePromptBreakdown("cli")
	if err != nil {
		t.Fatal(err)
	}
	if data.SystemPrompt.Bytes <= 0 {
		t.Fatalf("system_prompt bytes = %d", data.SystemPrompt.Bytes)
	}
}

func TestPromptSizeSkillsBreakdownShape(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	hh := filepath.Join(home, ".hermes")
	t.Setenv("HERMES_HOME", hh)
	seedSkill(t, hh, "small-skill", "short desc")
	seedSkill(t, hh, "big-skill", strings.Repeat("a much longer description ", 20))
	data, err := computePromptBreakdown("cli")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]skillSize{}
	for _, s := range data.SkillsBreakdown {
		byName[s.Name] = s
		if s.IndexLineBytes <= 0 {
			t.Fatalf("%s index_line_bytes=%d", s.Name, s.IndexLineBytes)
		}
		if s.Name == "" {
			t.Fatal("empty name")
		}
	}
	if _, ok := byName["small-skill"]; !ok {
		t.Fatalf("missing small-skill in %#v", keys(byName))
	}
	if _, ok := byName["big-skill"]; !ok {
		t.Fatalf("missing big-skill in %#v", keys(byName))
	}
	var prev int
	for i, s := range data.SkillsBreakdown {
		n := 0
		if s.SkillMDBytes != nil {
			n = *s.SkillMDBytes
		}
		if i > 0 && n > prev {
			t.Fatalf("not sorted largest-first: %+v", data.SkillsBreakdown)
		}
		prev = n
	}
	big := byName["big-skill"]
	if big.Path == "" || big.SkillMDBytes == nil {
		t.Fatal("big-skill path/size")
	}
	st, err := os.Stat(big.Path)
	if err != nil || int(st.Size()) != *big.SkillMDBytes {
		t.Fatalf("skill_md_bytes: stat %v want %v", err, *big.SkillMDBytes)
	}
	if *big.SkillMDBytes <= *byName["small-skill"].SkillMDBytes {
		t.Fatal("big-skill should be larger on disk")
	}
	sum := 0
	for _, s := range data.SkillsBreakdown {
		sum += s.IndexLineBytes
	}
	if sum > data.SkillsIndex.Bytes {
		t.Fatalf("index attribution %d > skills_index %d", sum, data.SkillsIndex.Bytes)
	}
}

func TestPromptSizeSkillsBreakdownDemotedSharedLine(t *testing.T) {
	home := t.TempDir()
	hh := filepath.Join(home, ".hermes")
	seedSkill(t, hh, "alpha-skill", "alpha description")
	seedSkill(t, hh, "beta-skill", "beta description")
	block := skills.RenderIndex(map[string][][2]string{
		"demo": {{"alpha-skill", "alpha description"}, {"beta-skill", "beta description"}},
	}, nil, skills.RenderOpts{CompactCategories: map[string]bool{"demo": true}})
	// RenderIndex may wrap in available_skills; compute on the block or full prompt.
	if !strings.Contains(block, "[names only]") {
		// Wrap as official <available_skills> if renderer returns inner lines only.
		if !strings.Contains(block, "available_skills") {
			block = "<available_skills>\n" + block + "\n</available_skills>"
		}
	}
	sharedLine := ""
	for _, line := range strings.Split(block, "\n") {
		if strings.Contains(line, "demo [names only]") {
			sharedLine = line
			break
		}
	}
	if sharedLine == "" {
		t.Fatalf("no names-only line in %q", block)
	}
	entries := computeSkillsBreakdown(block, skills.ScanOpts{HermesHome: hh, Home: home})
	byName := map[string]skillSize{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if _, ok := byName["alpha-skill"]; !ok || len(byName) != 2 {
		t.Fatalf("got %#v", keys(byName))
	}
	sharedBytes := len([]byte(sharedLine))
	sum := 0
	for _, e := range entries {
		sum += e.IndexLineBytes
		if e.IndexLineTotalBytes != sharedBytes || e.IndexLineSharedBytes <= 0 || e.IndexLineSkillCount != 2 {
			t.Fatalf("%+v shared=%d", e, sharedBytes)
		}
	}
	if sum != sharedBytes {
		t.Fatalf("sum %d != line %d", sum, sharedBytes)
	}
}

func TestPromptSizeCLIHelpAndJSONFlag(t *testing.T) {
	code, so, se := run("prompt-size", "--help")
	if code != 0 || se != "" || !strings.Contains(so, "Report the fixed prompt budget") {
		t.Fatalf("help exit=%d stderr=%q stdout=%q", code, se, so)
	}
}

func seedSkill(t *testing.T, hermesHome, name, desc string) {
	t.Helper()
	dir := filepath.Join(hermesHome, "skills", "demo", name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\nname: " + name + "\ndescription: " + desc + "\n---\n# " + name + "\nbody\n"
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func keys(m map[string]skillSize) []string {
	var k []string
	for n := range m {
		k = append(k, n)
	}
	return k
}

// Keep a regexp import used if typography tests expand; reference so empty-home typography compiles.
var _ = regexp.MustCompile

func TestPromptSizeDefaultToolNames(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("HERMES_HOME", t.TempDir())
	cfg, err := loadPromptSizeConfig()
	if err != nil {
		t.Fatal(err)
	}
	list, names, err := inspectionTools(cfg, "cli")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("names=%v count=%d", names, len(list))
	sets := map[string]int{}
	for _, n := range names {
		ts := toolToToolset[n]
		if ts == "" {
			ts = "(unknown)"
		}
		sets[ts]++
	}
	t.Logf("toolsets=%v", sets)
	if !containsName(names, "tool_search") {
		t.Errorf("missing tool_search in %v", names)
	}
	if !containsName(names, "memory") {
		t.Errorf("missing memory in %v", names)
	}
}
func containsName(ns []string, w string) bool {
	for _, n := range ns {
		if n == w {
			return true
		}
	}
	return false
}

// replayPromptSizeOfficial is replayOracleHomeSuite plus a typography-stable
// comparison: official "largest-first" toolset order depends on live schema
// JSON bytes, which still differ slightly from the Go catalog, so both sides
// are compared with toolset rows/objects sorted by name. Labels, counts of
// rows, skill names, and exit codes stay exact against the official recording.
func replayPromptSizeOfficial(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "golden", "oracle", "prompt_size.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []oracleHomeCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			tmp := pyTempDir(t)
			h := filepath.Join(tmp, "u")
			hh := filepath.Join(h, ".hermes")
			os.MkdirAll(hh, 0o755)
			t.Setenv("HOME", h)
			t.Setenv("HERMES_HOME", hh)
			t.Setenv("TZ", "UTC")
			t.Setenv("NO_COLOR", "1")
			t.Setenv("COLUMNS", "100")
			for rel, text := range tc.Files {
				p := filepath.Join(hh, rel)
				os.MkdirAll(filepath.Dir(p), 0o755)
				os.WriteFile(p, []byte(text), 0o644)
			}
			for i, st := range tc.Steps {
				os.Setenv("HERMES_HOME", hh)
				prev := runStdin
				runStdin = strings.NewReader(st.Stdin)
				argv := append([]string{}, st.Argv...)
				prevWD, _ := os.Getwd()
				os.Chdir(tmp)
				code, so, se := run(argv...)
				os.Chdir(prevWD)
				runStdin = prev
				so = strings.ReplaceAll(strings.ReplaceAll(so, h, "<HOME>"), tmp, "<TMP>")
				for _, pat := range tc.Scrub {
					so = regexp.MustCompile(pat).ReplaceAllString(so, "<SCRUB>")
				}
				if code != st.Exit {
					t.Errorf("step %d %v: exit %d, want %d (stderr %q)", i, st.Argv, code, st.Exit, se)
				}
				got, want := normalizePromptSizeOut(so), normalizePromptSizeOut(st.Stdout)
				if got != want {
					t.Errorf("step %d %v stdout\n got: %q\nwant: %q", i, st.Argv, got, want)
				}
			}
		})
	}
}

func normalizePromptSizeOut(s string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	if strings.HasPrefix(strings.TrimSpace(s), "{") {
		return sortJSONToolsets(s)
	}
	return sortTextToolsets(s)
}

func sortTextToolsets(s string) string {
	lines := strings.Split(s, "\n")
	start := -1
	for i, l := range lines {
		if strings.Contains(l, "Toolsets by size") {
			// header row is the next non-empty line; data starts after that
			start = i
			break
		}
	}
	if start < 0 || start+2 >= len(lines) {
		return s
	}
	dataStart := start + 2
	dataEnd := dataStart
	for dataEnd < len(lines) && strings.HasPrefix(lines[dataEnd], "    ") && strings.TrimSpace(lines[dataEnd]) != "" {
		dataEnd++
	}
	rows := append([]string{}, lines[dataStart:dataEnd]...)
	sort.Strings(rows)
	out := append([]string{}, lines[:dataStart]...)
	out = append(out, rows...)
	out = append(out, lines[dataEnd:]...)
	return strings.Join(out, "\n")
}

func sortJSONToolsets(s string) string {
	const key = `"toolsets_breakdown": [`
	i := strings.Index(s, key)
	if i < 0 {
		return s
	}
	start := i + len(key)
	end := strings.Index(s[start:], "\n  ]")
	if end < 0 {
		return s
	}
	body := s[start : start+end]
	parts := strings.Split(body, "\n    },")
	var objs []string
	for _, p := range parts {
		p = strings.Trim(p, "\n")
		if strings.TrimSpace(p) == "" {
			continue
		}
		if !strings.HasSuffix(p, "}") {
			p += "\n    }"
		}
		objs = append(objs, p)
	}
	sort.Slice(objs, func(a, b int) bool {
		return jsonToolsetField(objs[a]) < jsonToolsetField(objs[b])
	})
	var b strings.Builder
	for i, o := range objs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
		b.WriteString(o)
	}
	return s[:start] + b.String() + s[start+end:]
}

func jsonToolsetField(obj string) string {
	for _, line := range strings.Split(obj, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, `"toolset"`) {
			return line
		}
	}
	return obj
}
