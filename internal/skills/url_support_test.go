package skills

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSkillsURLSupportPaths(t *testing.T) {
	for _, s := range []string{"references/../../outside", "[doc](scripts/%2e%2e/file)", "assets/sub/../out"} {
		if _, ok := skillSupportPaths(s); ok {
			t.Error(s)
		}
	}
	got, ok := skillSupportPaths("[doc](./quick-start.md#head) [external](../other.md) [self](skill.md) references/LICENSE [src](scripts/one.py?token=example) assets/*.png")
	if !ok || !reflect.DeepEqual(got, []string{"quick-start.md", "references/LICENSE", "scripts/one.py"}) {
		t.Fatal(got)
	}
	for _, tc := range []struct{ path, name string }{{"SKILL.md", ""}, {"README.md", ""}, {"report.md", "report"}, {"demo/SKILL.md", "demo"}, {"index/SKILL.md", ""}, {"demo.md?v=2", "demo"}} {
		if got := resolvedURLName(nil, "https://example.invalid/"+tc.path); got != tc.name {
			t.Error(tc, got)
		}
	}
}

func TestSkillsURLDownloadsReferences(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/one/SKILL.md":
			fmt.Fprint(w, "[guide](./OVERVIEW.md) [logo](assets/logo.bin) [missing](references/absent.md)")
		case "/one/OVERVIEW.md":
			fmt.Fprint(w, "guide")
		case "/one/assets/logo.bin":
			w.Write([]byte{0, 1, 254, 255})
		default:
			http.NotFound(w, r)
		}
	}))
	defer s.Close()
	adapter := UrlSource{}
	t.Setenv("HERMES_ALLOW_PRIVATE_URLS", "")
	if b := adapter.Fetch(s.URL + "/one/SKILL.md"); b != nil {
		t.Fatal("private URL unexpectedly accepted")
	}
	t.Setenv("HERMES_ALLOW_PRIVATE_URLS", "1")
	b := adapter.Fetch(s.URL + "/one/SKILL.md?rev=2")
	if b == nil || len(b.Files) != 3 || b.Files["OVERVIEW.md"] != "guide" || b.Files["assets/logo.bin"] != string([]byte{0, 1, 254, 255}) {
		t.Fatal(b)
	}
	if adapter.matches("https://example.invalid/.well-known/skills/test.md") {
		t.Fatal("claimed discovery URL")
	}
	for _, url := range []string{"http://169.254.169.254/", "http://user:pass@example.invalid", "file:///tmp/x", "http://[::]/"} {
		if err := checkSkillFetchURL(url); err == nil || !strings.Contains(err.Error(), "unsafe") {
			t.Error(url)
		}
	}
}
