package locales

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("HERMES_HOME", h)
	t.Setenv("HERMES_BUNDLED_LOCALES", "")
	t.Setenv("HERMES_BUNDLED_PLUGINS", "")
	return h
}
func TestCatalogsMatchOfficial(t *testing.T) {
	c := New(fixture(t))
	if opts := c.Languages(); !reflect.DeepEqual(opts, metadata.Options) || len(opts) != 17 {
		t.Fatal(opts)
	}
	data, e := os.ReadFile("testdata/catalog_hashes.json")
	if e != nil {
		t.Fatal(e)
	}
	var want map[string]string
	if e = json.Unmarshal(data, &want); e != nil || len(want) != 68 {
		t.Fatal(e)
	}
	for id, digest := range want {
		lang, surface, _ := strings.Cut(id, ".")
		values := c.Messages(lang, surface)
		if surface == "render" {
			values = c.bundled(key{lang, "core"})
		}
		h := sha256.New()
		for _, k := range slices.Sorted(maps.Keys(values)) {
			fmt.Fprintf(h, "%s\x00%s\x00", k, values[k])
		}
		if got := fmt.Sprintf("%x", h.Sum(nil)); got != digest {
			t.Errorf("%s %d keys, got %s want %s", id, len(values), got, digest)
		}
	}
}
func TestLocaleLayers(t *testing.T) {
	h := fixture(t)
	add := func(rel, body string) {
		path := filepath.Join(h, rel)
		if e := os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(path, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	add("locales/pl.yaml", "hello:\n  world: hello\nskip: 1\n")
	add("locales/pl.desktop.yaml", "hello: desktop")
	add("locales/zh.tui.yaml", "hello: overlay")
	add("locales/zz.tiu.yaml", "ignore: bad")
	add("locales/bb.yaml", "invalid: [")
	c := New(h)
	if c.Resolve(" ZH_tw ") != "zh-hant" || c.Resolve("Deutsch") != "de" || c.Resolve("pl-PL") != "pl" || c.Resolve("zz") != "en" {
		t.Fatal(c.Languages())
	}
	if m := c.Messages("pl", "core"); len(m) != 1 || m["hello.world"] != "hello" {
		t.Fatal(m)
	}
	if m := c.Messages("zh", "tui"); len(m) < 100 || m["hello"] != "overlay" {
		t.Fatal(len(m), m["hello"])
	}
	if val := c.Text("pl", "hello.world"); val != "hello" {
		t.Fatal(val)
	}
	if v := New(t.TempDir()).Resolve("pl"); v != "en" {
		t.Fatal(v)
	}
	add("config.yaml", "plugins:\n  enabled: [language-test]\n")
	add("plugins/language-test/plugin.yaml", "name: language-test\nversion: '1.0'\nprovides_locales:\n  - id: pl\n    endonym: Polski\n")
	add("plugins/language-test/__init__.py", "raise RuntimeError('data-only plugin must not be imported')\n")
	add("plugins/language-test/locales/pl.yaml", "hello.world: plugin")
	c = New(h)
	if got := c.Text("pl", "hello.world"); got != "plugin" {
		t.Error(got)
	}
	if o := c.options["pl"]; o.Endonym != "Polski" || o.Source != "plugin:language-test" || !slices.Equal(o.Surfaces, []string{"core", "desktop"}) {
		t.Fatal(o)
	}
}
