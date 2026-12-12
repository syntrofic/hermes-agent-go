package agentimport

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/cron"
)

func setup(t *testing.T, name string) (Options, *bytes.Buffer) {
	t.Helper()
	user := t.TempDir()
	root := filepath.Join(user, ".hermes")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", user)
	t.Setenv("HERMES_HOME", root)
	t.Setenv("NO_COLOR", "1")
	t.Setenv("TERM", "dumb")
	for _, name := range strings.Fields("TELEGRAM DISCORD SLACK WHATSAPP SIGNAL MATRIX QQBOT FEISHU DINGTALK MATTERMOST") {
		t.Setenv(name+"_HOME_CHANNEL", "")
	}
	var out bytes.Buffer
	return Options{Agent: name, UserHome: user, Display: "~/.hermes", Home: root, Out: &out, Yes: true}, &out
}

func mustRead(t *testing.T, root, rel string) string {
	t.Helper()
	raw, e := read(filepath.Join(root, rel))
	if e != nil {
		t.Fatal(e)
	}
	return string(raw)
}

func TestGrokImportAndRoutines(t *testing.T) {
	o, out := setup(t, "grok-bot")
	data := `{"format":"grok-bot-export","version":1,"bots":[{"name":"Alpha","instructions":"Sample role","memories":["Remember this."],"user_facts":["Prefers short answers"],"skills":[{"name":"Brief","instructions":"Summarize text"}],"routines":[{"name":"Daily","schedule_cron":"0 9 * * *","timezone":"Asia/Shanghai","skills":["Brief"],"instruction":"Brief news"},{"name":"Event","trigger":"webhook","instruction":"Read payload"},{"name":"Later","schedule_text":"when ready","instruction":"No schedule"}],"apps":[{"name":"Shared","mcp_url":"https://example.invalid"}]},{"name":"Skip","instructions":"Do not copy"},]}`
	o.Source = "-"
	o.Bots = []string{"ALPHA"}
	for _, dry := range []bool{true, false} {
		o.DryRun = dry
		o.In = strings.NewReader(data)
		out.Reset()
		if code := o.Run(); code != 0 {
			t.Fatalf("dry %v code %d output %s", dry, code, out)
		}
		if dry {
			dirs, _ := os.ReadDir(o.Home)
			if len(dirs) != 0 {
				t.Fatalf("dry run wrote files %v", dirs)
			}
		}
	}
	if !strings.Contains(mustRead(t, o.Home, "SOUL.md"), "Sample role") || !strings.Contains(mustRead(t, o.Home, "memories/MEMORY.md"), "Remember this.") || !strings.Contains(mustRead(t, o.Home, "skills/grok-bot-imports/brief/SKILL.md"), "Summarize text") {
		t.Fatalf("missing bot content %s", out)
	}
	notes := mustRead(t, o.Home, "grok-bot-import/alpha-event-routines.md")
	if !strings.Contains(notes, "Read payload") || !strings.Contains(notes, "No schedule") {
		t.Fatalf("notes %s", notes)
	}
	jobs, e := cron.NewStore(o.Home).Load()
	if e != nil || len(jobs.Jobs) != 1 {
		t.Fatalf("jobs %v %v %s", jobs, e, out)
	}
	job := jobs.Jobs[0]
	if job.Name != "Alpha: Daily" || job.Enabled || job.State != "paused" || job.Timezone != "Asia/Shanghai" || !slices.Equal(job.Skills, []string{"brief"}) || !strings.Contains(out.String(), "cron resume "+job.ID) {
		t.Fatalf("job %#v %s", job, out)
	}
	o.In = strings.NewReader(data)
	out.Reset()
	if o.Run() != 0 {
		t.Fatal(out.String())
	}
	jobs, _ = cron.NewStore(o.Home).Load()
	if len(jobs.Jobs) != 1 {
		t.Fatal("duplicated routine")
	}
}

func TestBotSecretFiltering(t *testing.T) {
	o, out := setup(t, "grok-bot")
	o.Source = "-"
	o.In = strings.NewReader(`{"format":"grok-bot-export","bots":[{"name":"A","password":"do-not-read"}]}`)
	if code := o.Run(); code != 1 || strings.Contains(out.String(), "do-not-read") || regular(filepath.Join(o.Home, "SOUL.md")) {
		t.Fatalf("rejected %d %s", code, out)
	}
	o.In = strings.NewReader(`{"bots":[{"name":"A","instructions":"fake sk-abcdefghijklmnopqrstuv","skills":[{"name":"missing","path":"/does/not/exist"}]}]}`)
	if code := o.Run(); code != 0 || !strings.Contains(mustRead(t, o.Home, "SOUL.md"), "[redacted]") || strings.Contains(out.String(), "abcdefghijklmnopqrstuv") {
		t.Fatalf("redaction %d %s", code, out)
	}
}

func TestOpenBotReadOnlyWAL(t *testing.T) {
	o, out := setup(t, "openbot")
	folder := filepath.Join(o.UserHome, ".config", "OpenBot")
	if e := os.MkdirAll(folder, 0700); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(folder, "openbot.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	_, e = db.Exec(`PRAGMA journal_mode=WAL;PRAGMA wal_autocheckpoint=0;
 CREATE TABLE projection_agents(agent_id TEXT,agent_json TEXT,sort_order INT);
 INSERT INTO projection_agents VALUES('a','{"name":"One","description":"Test instructions"}',1);
 CREATE TABLE projection_agent_routines(agent_id TEXT,routine_id TEXT,name TEXT,instruction TEXT,active INT,created_at INTEGER);
 INSERT INTO projection_agent_routines VALUES('a','job','Check','Read reports',1,0);
 CREATE TABLE projection_routine_triggers(routine_id TEXT,schedule_json TEXT);
 INSERT INTO projection_routine_triggers VALUES('job','{"kind":"daily","time":"07:05"}');
 CREATE TABLE projection_agent_memories(agent_id TEXT,text TEXT,created_at INTEGER);
 INSERT INTO projection_agent_memories VALUES('a','Retain test note',1);
 CREATE TABLE projection_mcp_servers(name TEXT,enabled INTEGER,position INTEGER,command TEXT,env_json TEXT);
 INSERT INTO projection_mcp_servers VALUES('sample',1,1,'example-tool','[{"key":"API_KEY","value":"synthetic-secret"},{"key":"LANG","value":"en"}]');`)
	if e != nil {
		t.Fatal(e)
	}
	o.ActivateRoutines = true
	if c := o.Run(); c != 0 {
		t.Fatalf("code %d %s", c, out)
	}
	cfg := mustRead(t, o.Home, "config.yaml")
	if !strings.Contains(cfg, "LANG: en") || strings.Contains(cfg, "synthetic-secret") || !strings.Contains(mustRead(t, o.Home, "memories/MEMORY.md"), "Retain test note") {
		t.Fatalf("cfg %s %s", cfg, out)
	}
	jobs, e := cron.NewStore(o.Home).Load()
	if e != nil || len(jobs.Jobs) != 1 || !jobs.Jobs[0].Enabled {
		t.Fatalf("jobs %v %v %s", jobs, e, out)
	}
	if jobs.Jobs[0].ScheduleDisplay != "5 7 * * *" {
		t.Fatal(jobs.Jobs[0].ScheduleDisplay)
	}
}

func TestAgentImportPolicyMatchesOfficial(t *testing.T) {
	raw, e := os.ReadFile("../../testdata/golden/agent_import.json")
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Markdown []struct {
			Input  string
			Output []string
		}
		Schedules []struct {
			Schedule     obj
			Zone, Output string
		}
		Rules []struct {
			Input  string
			Secret bool
		}
		Grok []struct {
			Input    string
			Output   []obj
			Redacted int
		}
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Markdown)*len(f.Schedules)*len(f.Rules)*len(f.Grok) == 0 {
		t.Fatal("empty fixture")
	}
	for i, x := range f.Markdown {
		if got := entries(x.Input); !slices.Equal(got, x.Output) {
			t.Errorf("markdown %d got %v expected %v", i, got, x.Output)
		}
	}
	for i, x := range f.Schedules {
		if got := openBotSchedule(x.Schedule, x.Zone); got != x.Output {
			t.Errorf("schedule %d got %q want %q", i, got, x.Output)
		}
	}
	for i, x := range f.Rules {
		if got := secretKey.MatchString(x.Input); got != x.Secret {
			t.Errorf("secret key %d got %v", i, got)
		}
	}
	for i, x := range f.Grok {
		got, n, e := parseExport(x.Input)
		if e != nil || n != x.Redacted || !reflect.DeepEqual(got, x.Output) {
			t.Errorf("grok %d got %v %d %v expected %v", i, got, n, e, x.Output)
		}
	}
}

func TestOpenClawPlanBackupAndApply(t *testing.T) {
	o, out := setup(t, "openclaw")
	o.Source = filepath.Join(o.UserHome, ".openclaw")
	for name, value := range map[string]string{
		"openclaw.json":                               `{"agents":{"defaults":{"model":{"primary":"demo"},"timeoutSeconds":600,"thinkingDefault":"adaptive"}},"channels":{"telegram":{"botToken":"synthetic-redacted"}},"mcp":{"servers":{"demo":{"command":"example","env":{"TOKEN":"omit-this","LANG":"en"}}}},"models":{"providers":{"openai":{"apiKey":"synthetic-provider"}}}}`,
		"workspace/SOUL.md":                           "OpenClaw reads ~/.openclaw/ here.\n",
		"workspace/USER.md":                           "- Uses short answers",
		"workspace/MEMORY.md":                         "- Runs tests",
		"workspace/memory/day.md":                     "- Uses editor",
		"workspace/skills/sample/SKILL.md":            "Example",
		"workspace/TOOLS.md":                          "Check tools",
		"credentials/telegram-default-allowFrom.json": `{"allowFrom":[123,"234"]}`,
		"exec-approvals.json":                         `{"agents":{"main":{"allowlist":[{"pattern":"go test *"}]}}}`,
	} {
		if e := write(o.Source, name, []byte(value)); e != nil {
			t.Fatal(e)
		}
	}
	if e := write(o.Home, "config.yaml", []byte("# preserve\nuser: true\n")); e != nil {
		t.Fatal(e)
	}
	o.DryRun = true
	if c := o.Run(); c != 0 || !strings.Contains(out.String(), "Migration Preview") {
		t.Fatalf("dry %d %s", c, out)
	}
	if dirs, _ := os.ReadDir(o.Home); len(dirs) != 1 {
		t.Fatalf("preview wrote %v", dirs)
	}
	o.DryRun = false
	out.Reset()
	if c := o.Run(); c != 0 || !strings.Contains(out.String(), "Pre-migration backup:") {
		t.Fatalf("run %d %s", c, out)
	}
	if got := mustRead(t, o.Home, "SOUL.md"); got != "Hermes reads ~/.hermes/ here.\n" {
		t.Fatalf("soul %q", got)
	}
	if got := mustRead(t, o.Home, ".env"); got != "TELEGRAM_ALLOWED_USERS=123,234\n" {
		t.Fatalf("non-secret settings %q", got)
	}
	cfg := mustRead(t, o.Home, "config.yaml")
	for _, key := range []string{"# preserve", "default: demo", "max_turns: 60", "go test *", "LANG: en"} {
		if !strings.Contains(cfg, key) {
			t.Errorf("missing %q in %s", key, cfg)
		}
	}
	if strings.Contains(cfg, "omit-this") || strings.Contains(out.String(), "synthetic-") {
		t.Fatal("found secret in output")
	}
	for _, name := range []string{"memories/USER.md", "memories/MEMORY.md", "skills/openclaw-imports/sample/SKILL.md"} {
		_ = mustRead(t, o.Home, name)
	}
	reports, _ := filepath.Glob(filepath.Join(o.Home, "migration/openclaw/*/report.json"))
	if len(reports) != 1 {
		t.Fatalf("reports %v", reports)
	}
	if e := write(o.Home, "SOUL.md", []byte("private")); e != nil {
		t.Fatal(e)
	}
	out.Reset()
	if c := o.Run(); c == 0 || mustRead(t, o.Home, "SOUL.md") != "private" || !strings.Contains(out.String(), "Refusing to apply") {
		t.Fatalf("conflict %d %s", c, out)
	}
	o.MigrateSecrets = true
	o.Overwrite = true
	if c := o.Run(); c != 0 {
		t.Fatalf("secrets %d %s", c, out)
	}
	env := mustRead(t, o.Home, ".env")
	if !strings.Contains(env, "OPENAI_API_KEY=synthetic-provider") || !strings.Contains(env, "TELEGRAM_BOT_TOKEN=synthetic-redacted") || strings.Contains(out.String(), "synthetic-") {
		t.Fatalf("allowlisted env %s", out)
	}
}
