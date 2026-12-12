package backup

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func fixture(t *testing.T) (Options, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, ".hermes")
	if e := os.MkdirAll(home, 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", root)
	t.Setenv("HERMES_HOME", home)
	var out bytes.Buffer
	return Options{Home: home, UserHome: root, Display: "~/.hermes", Output: filepath.Join(root, "data.zip"), Keep: 3, Force: true, Out: &out}, &out
}
func put(t *testing.T, base, rel, body string) string {
	t.Helper()
	target := filepath.Join(base, rel)
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return target
}
func read(t *testing.T, p string) string {
	t.Helper()
	data, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	return string(data)
}
func pack(t *testing.T, p string, entries ...string) {
	t.Helper()
	f, e := os.Create(p)
	if e != nil {
		t.Fatal(e)
	}
	z := zip.NewWriter(f)
	for i := 0; i < len(entries); i += 2 {
		w, e := z.CreateHeader(&zip.FileHeader{Name: entries[i], Method: zip.Store})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(w, entries[i+1]); e != nil {
			t.Fatal(e)
		}
	}
	if e = z.Close(); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
}

func TestBackupFullRestoreLiveWAL(t *testing.T) {
	o, out := fixture(t)
	dbPath := filepath.Join(o.Home, "state.db")
	db, e := sql.Open("sqlite", dbPath)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, e := db.Exec(`PRAGMA journal_mode=WAL;PRAGMA wal_autocheckpoint=0;
 CREATE TABLE sessions(id INTEGER); CREATE TABLE messages(text TEXT);
 CREATE TABLE runtime_epoch(singleton INTEGER PRIMARY KEY, epoch INTEGER,instance_id TEXT);
 INSERT INTO runtime_epoch VALUES (1,3,'old'); INSERT INTO sessions VALUES(1); INSERT INTO messages VALUES('one');`); e != nil {
		t.Fatal(e)
	}
	if !exists(dbPath + "-wal") {
		t.Fatal("expected WAL")
	}
	put(t, o.Home, "config.yaml", "model: backup\n")
	put(t, o.Home, ".env", "TEST_DUMMY=dummy")
	put(t, o.Home, "cache/images/photo", "data")
	put(t, o.Home, "skills/example/hermes-agent/skill.md", "nested")
	put(t, o.Home, "profiles/p/cache/generated/output", "output")
	for _, rel := range strings.Fields("hermes-agent/src node_modules/file backups/old.zip cache/catalog.json cache/other/skip models/data profiles/p/models/skip profiles/p/browser_profiles/skip profiles/p/browser-profile/skip profiles/p/runtime/provider-plugins/x .git/x logs/example.pyc portal-recovery/file state.db.retired-wal-1/db gateway.pid") {
		put(t, o.Home, rel, "skip")
	}
	ext := put(t, o.UserHome, ".honcho/settings.json", "{}")
	o.ExternalPaths = []string{filepath.Dir(ext)}
	if e := os.Symlink(ext, filepath.Join(o.Home, "linked")); e != nil {
		t.Fatal(e)
	}
	if c := o.Full(); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	z, e := zip.OpenReader(o.Output)
	if e != nil {
		t.Fatal(e)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
	}
	z.Close()
	sort.Strings(names)
	want := []string{".env", "_external/.honcho/settings.json", "cache/images/photo", "config.yaml", "profiles/p/cache/generated/output", "skills/example/hermes-agent/skill.md", "state.db"}
	if !slices.Equal(names, want) {
		t.Fatalf("files %q", names)
	}
	if _, e = db.Exec("UPDATE runtime_epoch SET epoch=8; INSERT INTO messages VALUES ('two')"); e != nil {
		t.Fatal(e)
	}
	st, _ := os.Stat(dbPath)
	put(t, o.Home, "config.yaml", "model: replaced\n")
	put(t, o.UserHome, ".honcho/settings.json", "changed")
	out.Reset()
	if c := o.Import(o.Output); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	var n, epoch int
	if err := db.QueryRow("SELECT (SELECT count(*) FROM messages), epoch FROM runtime_epoch").Scan(&n, &epoch); err != nil || n != 1 || epoch != 8 {
		t.Fatalf("n=%d epoch=%d %v %s", n, epoch, err, out)
	}
	after, _ := os.Stat(dbPath)
	if !os.SameFile(st, after) || !strings.Contains(out.String(), "Session data replaced by older backup contents") || read(t, ext) != "{}" {
		t.Fatalf("unexpected restore %s", out)
	}
	if read(t, filepath.Join(o.Home, "config.yaml")) != "model: backup\n" {
		t.Fatal("configuration not restored")
	}
	for _, rel := range []string{"config.yaml", ".env", "state.db"} {
		st, e := os.Stat(filepath.Join(o.Home, rel))
		if e != nil || st.Mode().Perm() != 0600 {
			t.Errorf("permissions %s %v", rel, e)
		}
	}
}

func TestBackupQuickAndRetention(t *testing.T) {
	o, out := fixture(t)
	put(t, o.Home, "config.yaml", "test")
	put(t, o.Home, "pairing/ok.json", "true")
	put(t, o.Home, "kanban/boards/a/workspaces/file", "skip")
	put(t, o.Home, "kanban/boards/a/attachments/file", "skip")
	put(t, o.Home, "kanban/boards/a/data", "meta")
	put(t, o.Home, "cron/jobs.json", "[]")
	put(t, o.Home, "cron/executions.db", strings.Repeat("\x00", 150))
	prior := put(t, o.Home, "state-snapshots/20000101-000000/manifest.json", "{}")
	o.Label = "test"
	id, e := o.CreateQuick(1, 0)
	if e != nil || id == "" {
		t.Fatalf("%v %s", e, out)
	}
	if !exists(prior) || !strings.Contains(out.String(), "looks ZEROED") {
		t.Fatalf("missing diagnostic %s", out)
	}
	var manifest struct {
		Files  map[string]int64
		Failed []string `json:"failed_dbs"`
	}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(QuickRoot(o.Home), id, "manifest.json"))), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Files) != 4 || !slices.Equal(manifest.Failed, []string{"cron/executions.db"}) {
		t.Fatalf("%#v", manifest)
	}
	if e := os.Remove(filepath.Join(o.Home, "cron/executions.db")); e != nil {
		t.Fatal(e)
	}
	next, e := o.CreateQuick(1, 0)
	if e != nil || next == id || exists(prior) || len(ListQuickSnapshots(o.Home, 99)) != 1 {
		t.Fatalf("%v old %s new %s", e, id, next)
	}
	o.Label = "../../unsafe"
	if o.Quick() == 0 {
		t.Fatal("accepted unsafe label")
	}
	o.Label = ""
	lock, e := backupLock(o.Home)
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	if c := o.Full(); c != 2 || !strings.Contains(out.String(), "another Hermes backup is already running") {
		t.Fatalf("lock %d %s", c, out)
	}
}

func TestBackupIncompleteDoesNotRotate(t *testing.T) {
	o, out := fixture(t)
	old := put(t, o.UserHome, "hermes-backup-2000.zip", "old")
	bad := put(t, o.Home, "state.db", "not SQLite")
	put(t, o.Home, "config.yaml", "agent: test")
	o.Output = filepath.Join(o.UserHome, "hermes-backup-2030.zip")
	o.Keep = 1
	if c := o.Full(); c != 1 || !exists(old) || !strings.Contains(out.String(), "state.db: SQLite safe copy failed") {
		t.Fatalf("%d %s", c, out)
	}
	if err := os.Remove(bad); err != nil {
		t.Fatal(err)
	}
	if c := o.Full(); c != 0 || exists(old) || !strings.Contains(out.String(), "Pruned") {
		t.Fatalf("%d %s", c, out)
	}
}

func TestBackupImportProtection(t *testing.T) {
	o, out := fixture(t)
	cfg := put(t, o.Home, "config.yaml", "keep")
	pack(t, o.Output, ".hermes/config.yaml", "new", ".hermes/other", "member-corrupt")
	data := read(t, o.Output)
	if e := os.WriteFile(o.Output, []byte(strings.Replace(data, "member-corrupt", "member-changed", 1)), 0600); e != nil {
		t.Fatal(e)
	}
	if c := o.Import(o.Output); c != 1 || read(t, cfg) != "keep" || !strings.Contains(out.String(), "nothing was restored") {
		t.Fatalf("%d %s", c, out)
	}
	out.Reset()
	target := put(t, o.UserHome, "outside/unsafe", "keep")
	if e := os.Symlink(filepath.Dir(target), filepath.Join(o.Home, "linked")); e != nil {
		t.Fatal(e)
	}
	pack(t, o.Output, ".hermes/config.yaml", "new", ".hermes/../outside/unsafe", "bad", ".hermes/linked/unsafe", "bad", ".hermes/C:\\unsafe", "bad", ".hermes/gateway.pid", "stale", ".hermes/cron/jobs.db-wal", "stale", ".hermes/profiles/p/cache/catalog", "stale")
	if c := o.Import(o.Output); c != 1 || read(t, cfg) != "new" || read(t, target) != "keep" || !strings.Contains(out.String(), "Preserved 3 runtime") || !strings.Contains(out.String(), "Warnings (3 files skipped)") {
		t.Fatalf("%d %s", c, out)
	}
	if exists(filepath.Join(o.Home, "gateway.pid")) || exists(filepath.Join(o.Home, "cron/jobs.db-wal")) {
		t.Fatal("restored runtime")
	}
	pack(t, o.Output, "config.yaml", "replacement", "profiles/p/state.db", "bad-db")
	lock, err := exclusive(filepath.Join(o.Home, "profiles/p/gateway.lock"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if c := o.Import(o.Output); c != 1 || read(t, cfg) != "new" || !strings.Contains(out.String(), "Exclusive maintenance refused") {
		t.Fatalf("%d %s", c, out)
	}
	for i, want := range []int{1, 0, 0} {
		o.Force = false
		o.In = strings.NewReader([]string{"", "n\n", "\n"}[i])
		if c := o.Import(o.Output); c != want || read(t, cfg) != "new" {
			t.Fatalf("%d %s", c, out)
		}
	}
}

func TestBackupKeepHostUndo(t *testing.T) {
	o, out := fixture(t)
	cfg := put(t, o.Home, "config.yaml", "model: host\ndashboard:\n  port: 10\nobsolete: true\n")
	env := put(t, o.Home, ".env", "NOUS_TEST=first\nNOUS_TEST=local\nAPI_SERVER_KEY=dummy\nOLD=discard\n")
	auth := put(t, o.Home, "auth.json", `{"providers":{"nous":{"test":"keep"},"old":{}},"active_provider":"nous"}`)
	old := put(t, o.Home, "skills/old/SKILL.md", "old")
	keep := put(t, o.Home, "workspace/keep", "keep")
	install := put(t, o.Home, "install_id", "stable")
	profile := put(t, o.Home, "profiles/old/config.yaml", "model: old")
	pack(t, o.Output, "config.yaml", "# comment\nmodel: remote\ncron: {}\nnew: true\ngateway:\n  platforms:\n    discord:\n      enabled: true\n", ".env", "NOUS_TEST=source\nHERMES_OTHER=no\nTELEGRAM_BOT_TOKEN=synthetic\n", "auth.json", `{"providers":{"nous":{"test":"replace"},"new":{}},"active_provider":"new"}`, "install_id", "no", "skills/new/SKILL.md", "new", "profiles/new/.env", "SLACK_BOT_TOKEN=dummy\n")
	o.MessagingOff = true
	if c := o.Import(o.Output); c != 1 || !strings.Contains(out.String(), "--messaging-off needs --keep-host") {
		t.Fatalf("%d %s", c, out)
	}
	o.KeepHost = true
	out.Reset()
	if c := o.Import(o.Output); c != 0 {
		t.Fatalf("%d %s", c, out)
	}
	var settings object
	if err := yaml.Unmarshal([]byte(read(t, cfg)), &settings); err != nil {
		t.Fatal(err)
	}
	if settings["model"] != "host" || settings["new"] != true || settings["obsolete"] != nil || settings["cron"] != nil || sub(sub(settings, "platforms"), "discord")["enabled"] != false || sub(sub(settings, "platforms"), "telegram")["enabled"] != false {
		t.Fatalf("%v", settings)
	}
	if !strings.Contains(read(t, cfg), "# comment") || read(t, env) != "NOUS_TEST=local\nTELEGRAM_BOT_TOKEN=synthetic\nAPI_SERVER_KEY=dummy\n" {
		t.Fatalf("merge %s %s", read(t, cfg), read(t, env))
	}
	if !strings.Contains(read(t, auth), "keep") || strings.Contains(read(t, auth), "replace") || exists(old) || !exists(keep) || !exists(profile) || read(t, install) != "stable" {
		t.Fatalf("keep host %s", out)
	}
	if !strings.Contains(out.String(), "Messaging switched off: Discord, Telegram, Slack") {
		t.Fatalf("%s", out)
	}
	undo, _ := filepath.Glob(filepath.Join(o.Home, "backups/pre-transfer-*.zip"))
	if len(undo) != 1 {
		t.Fatal(fmt.Sprint(undo))
	}
	o.MessagingOff = false
	out.Reset()
	if code := o.Import(undo[0]); code != 0 || !exists(old) || exists(filepath.Join(o.Home, "skills/new/SKILL.md")) || exists(filepath.Join(o.Home, "profiles/new")) || !strings.Contains(read(t, cfg), "obsolete: true") {
		t.Fatalf("%d %s", code, out)
	}
}

func TestBackupPolicyMatchesOfficial(t *testing.T) {
	var cases struct {
		Paths []struct {
			Rel           string
			Exclude, Skip bool
		}
		Quick []string
		Env   []struct{ Archive, Live, Result string }
		Bots  []struct {
			Cfg, Merged object
			Env         string
			Disabled    []string
		}
	}
	if err := json.Unmarshal([]byte(read(t, "../../testdata/golden/backup.json")), &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases.Paths) < 100 || len(cases.Env) == 0 || len(cases.Bots) == 0 || !slices.Equal(cases.Quick, quickNames) {
		t.Fatalf("incomplete backup fixture")
	}
	o, _ := fixture(t)
	for _, c := range cases.Paths {
		put(t, o.Home, c.Rel, "data")
		if got := importSkip(c.Rel); got != c.Skip {
			t.Errorf("skip %s got %v want %v", c.Rel, got, c.Skip)
		}
	}
	files, _, e := collect(o.Home, o.Output)
	if e != nil {
		t.Fatal(e)
	}
	have := map[string]bool{}
	for _, x := range files {
		have[x.rel] = true
	}
	for _, c := range cases.Paths {
		if have[c.Rel] == c.Exclude {
			t.Errorf("archive %s present %v exclude %v", c.Rel, have[c.Rel], c.Exclude)
		}
	}
	for i, c := range cases.Env {
		if got := mergeEnv(c.Archive, c.Live); got != c.Result {
			t.Errorf("merge env %d got %q want %q", i, got, c.Result)
		}
	}
	for i, c := range cases.Bots {
		got := switchBotsOff(c.Cfg, c.Env)
		if !slices.Equal(got, c.Disabled) || !reflect.DeepEqual(c.Cfg, c.Merged) {
			t.Errorf("platforms %d got %v %v expected %v %v", i, c.Cfg, got, c.Merged, c.Disabled)
		}
	}
}
