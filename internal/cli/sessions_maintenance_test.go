package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestSessionsMaintenanceMatchesOfficial(t *testing.T) {
	data, err := os.ReadFile("../../testdata/golden/sessions_maintenance.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Args          []string
		Stdin, Stdout string
		Code          int
	}
	if err = json.Unmarshal(data, &cases); err != nil || len(cases) == 0 {
		t.Fatalf("fixture: %v", err)
	}
	seed, err := os.ReadFile("../../testdata/store/session_maintenance_seed.sql")
	if err != nil {
		t.Fatal(err)
	}
	dir := fixtureHome(t)
	t.Chdir(dir)
	path := filepath.Join(dir, "state.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.SQL.Exec(string(seed))
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { runStdin = nil }()
	clock := regexp.MustCompile("pre-clean-markers-backup-[0-9_]+")
	for _, tc := range cases {
		runStdin = strings.NewReader(tc.Stdin)
		code, so, se := run(append([]string{"sessions"}, tc.Args...)...)
		so = clock.ReplaceAllString(strings.ReplaceAll(so, dir, "$HOME"), "pre-clean-markers-backup-STAMP")
		if code != tc.Code || so != tc.Stdout || se != "" {
			t.Fatalf("args=%q stdin=%q: code %d want %d stderr=%q\ngot: %s\nwant: %s", tc.Args, tc.Stdin, code, tc.Code, se, so, tc.Stdout)
		}
	}
	backups, _ := filepath.Glob(path + ".pre-clean-markers-backup-*")
	if len(backups) != 1 {
		t.Fatalf("unexpected backups %q", backups)
	}
	for _, file := range []string{backups[0], path} {
		db, err = store.OpenReadOnly(file)
		if err != nil {
			t.Fatal(err)
		}
		var marker, calls, route, donor, skipped string
		err = db.SQL.QueryRow(`SELECT m.content,m.tool_calls,COALESCE(b.session_key,''),COALESCE(a.end_reason,''),g.system_prompt
            FROM messages m,sessions b,sessions a,sessions g WHERE m.id=100 AND b.id='b' AND a.id='a' AND g.id='sess-gamma'`).Scan(&marker, &calls, &route, &donor, &skipped)
		db.Close()
		if err != nil || calls != "[]" || skipped != "not evidence" {
			t.Fatalf("metadata altered: %v %q %q", err, calls, skipped)
		}
		if file == path {
			if marker != "" || route != "agent:main:telegram:dm:8" || donor != "superseded_by_repair" {
				t.Fatalf("incorrect repair: %q %q %q", marker, route, donor)
			}
		} else if marker != " [memory] " || route != "" || donor != "" {
			t.Fatal("incorrect snapshot")
		}
	}
}
