package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPreferencesStore(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HERMES_HOME", filepath.Join(root, "profiles", "example"))
	mux := (&Server{token: "test-only"}).Handler()
	call := func(method, body string, want int) preferenceState {
		t.Helper()
		r := httptest.NewRequest(method, "/api/ui-preferences", strings.NewReader(body))
		if want != 401 {
			r.Header.Set(SessionHeaderName, "test-only")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		var result preferenceState
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	call("GET", "", 401)
	call("PATCH", "{}", 401)
	path := filepath.Join(root, "ui-preferences.json")
	if a := call("PATCH", `{"seed":true,"values":{}}`, 200); a.Exists || a.Generation != nil || a.Values == nil {
		t.Fatal(a)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("empty seed created file")
	}
	a := call("PATCH", `{"values":{"hermes.desktop.lang":"zh","hermes-desktop-tab":"2"}}`, 200)
	if !a.Exists || a.Revision != 1 || len(*a.Generation) != 16 {
		t.Fatal(a)
	}
	b := call("PATCH", `{"seed":true,"values":{"hermes.desktop.lang":"en","hermes-desktop-tab":null,"hermes-onboarding-finished":"true"}}`, 200)
	if b.Revision != 2 || *a.Generation != *b.Generation || b.Values["hermes.desktop.lang"] != "zh" || b.Values["hermes-desktop-tab"] != "2" || len(b.Values) != 3 {
		t.Fatal(b)
	}
	call("PATCH", `{"values":{"hermes-desktop-tab":null}}`, 200)
	call("PATCH", `{"values":{"invalid":"no"}}`, 400)
	call("PATCH", `{"values":{"hermes.desktop.lang":4}}`, 422)
	if c := call("GET", "", 200); c.Revision != 3 || len(c.Values) != 2 {
		t.Fatal(c)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal(st, err)
	}
	if err := os.WriteFile(path, []byte("bad data"), 0600); err != nil {
		t.Fatal(err)
	}
	if d := call("GET", "", 200); d.Exists {
		t.Fatal(d)
	}
	e := call("PATCH", `{"values":{"hermes.desktop.lang":"fr"}}`, 200)
	if *e.Generation == *a.Generation || e.Revision != 1 {
		t.Fatal(e)
	}
	backup, _ := filepath.Glob(path + ".corrupt-*")
	if len(backup) != 1 {
		t.Fatal(backup)
	}
	if data, err := os.ReadFile(backup[0]); err != nil || !bytes.Equal(data, []byte("bad data")) {
		t.Fatal("lost old file")
	}
}

func TestPreferencesConcurrentWriters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ui-preferences.json")
	stale := path + ".lock"
	if err := os.Mkdir(stale, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for i := range 12 {
		group.Go(func() {
			v := fmt.Sprint(i)
			if _, _, err := savePreferences(t.Context(), path, preferencePatch{Changes: map[string]*string{"hermes.desktop.key" + v: &v}}); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	out, _, err := readPreferences(path)
	if err != nil || len(out.Values) != 12 || out.Revision != 12 {
		t.Fatalf("lost edits %+v, %v", out, err)
	}
}
