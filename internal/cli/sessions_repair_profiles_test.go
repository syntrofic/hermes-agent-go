package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/backup"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionsRepairProfilesMatchesOfficial(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/sessions_profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Args          []string
		Stdin, Stdout string
		Code          int
	}
	if err = json.Unmarshal(data, &cases); err != nil || len(cases) < 7 {
		t.Fatalf("fixture: %v", err)
	}
	root := fixtureHome(t)
	t.Setenv("GATEWAY_MULTIPLEX_PROFILES", "")
	work := filepath.Join(root, "profiles", "work")
	for _, dir := range []string{work, filepath.Join(root, "sessions")} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	fixture, err := os.ReadFile(store.DefaultPath(root))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(store.DefaultPath(work), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	for dir, file := range map[string]string{root: "profile_repair_seed.sql", work: "profile_repair_work.sql"} {
		sql, err := os.ReadFile("../../testdata/store/" + file)
		if err != nil {
			t.Fatal(err)
		}
		db, err := store.Open(store.DefaultPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		_, err = db.SQL.Exec(string(sql))
		db.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	for file, content := range map[string]string{
		"config.yaml":             "gateway:\n  multiplex_profiles: true\n",
		"gateway_voice_mode.json": `{"telegram:65":"all"}`,
		"sessions/sessions.json":  `{"agent:gone:local:dm:bad":{},"_saved":1}`,
		"gateway.pid":             fmt.Sprint(os.Getpid()),
	} {
		if err = os.WriteFile(filepath.Join(root, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if code, so, se := run("sessions", "repair-profiles", "--apply", "--json"); code != 1 || so != "" || !strings.Contains(se, "A gateway is running for: default (pid ") {
		t.Fatalf("live guard: %d %q %q", code, so, se)
	}
	if err = os.Remove(filepath.Join(root, "gateway.pid")); err != nil {
		t.Fatal(err)
	}
	clock := regexp.MustCompile("[0-9]{8}-[0-9]{6}-repair-profiles")
	defer func() { runStdin = nil }()
	for index, tc := range cases {
		runStdin = strings.NewReader(tc.Stdin)
		code, so, se := run(append([]string{"sessions"}, tc.Args...)...)
		so = clock.ReplaceAllString(so, "STAMP-repair-profiles")
		matches := so == tc.Stdout
		if !matches && strings.Contains(so, `"applied":`) {
			var got, want any
			matches = json.Unmarshal([]byte(so), &got) == nil && json.Unmarshal([]byte(tc.Stdout), &want) == nil && reflect.DeepEqual(got, want)
		}
		if code != tc.Code || !matches || se != "" {
			t.Fatalf("case %d args %q got code=%d stderr=%q\ngot: %s\nwant: %s", index, tc.Args, code, se, so, tc.Stdout)
		}
	}
	for _, dir := range []string{root, work} {
		snaps := backup.ListQuickSnapshots(dir, 20)
		if len(snaps) != 1 || snaps[0].Label != "repair-profiles" {
			t.Fatalf("snapshots %#v", snaps)
		}
	}
	if got := profileObject(filepath.Join(root, "gateway_voice_mode.json")); got == nil || got.M["work:telegram:65"] != "all" {
		t.Fatal("legacy voice map")
	}
	if got := profileObject(filepath.Join(root, "sessions", "sessions.json")); got == nil || len(got.Keys) != 1 || got.Keys[0] != "_saved" {
		t.Fatal("sessions mirror")
	}
	reader, err := store.OpenReadOnly(store.DefaultPath(work))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var key, receipt, origin string
	err = reader.SQL.QueryRow(`SELECT s.session_key,json_extract(s.origin_json,'$.profile'),json_extract(m.value,'$.entry.session_key')
       FROM sessions s,state_meta m WHERE s.id='old-one' AND m.key='gateway.local_policy.v1:renamed'`).Scan(&key, &origin, &receipt)
	if err != nil || key != "agent:work:local:dm:old-one" || origin != "work" || receipt != "agent:work:local:dm:renamed" {
		t.Fatalf("rekey: %q %q %q err=%v", key, origin, receipt, err)
	}
}
