package plugins

import "testing"

func TestAtCatalogPinParity(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	pin := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if !AtCatalogPin(map[string]any{"sha": sha, "pin": ""}, sha) {
		t.Fatal("sha match")
	}
	if !AtCatalogPin(map[string]any{"sha": "deadbeef", "pin": pin}, pin) {
		t.Fatal("pin match")
	}
	if !AtCatalogPin(map[string]any{"sha": stringsToUpper(sha), "pin": ""}, sha) {
		t.Fatal("case fold")
	}
	if AtCatalogPin(map[string]any{"sha": sha}, "cccccccccccccccccccccccccccccccccccccccc") {
		t.Fatal("mismatch")
	}
	if AtCatalogPin(nil, sha) || AtCatalogPin(map[string]any{"sha": sha}, "") {
		t.Fatal("empty")
	}
}

func stringsToUpper(s string) string {
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

func TestCatalogSHAShort(t *testing.T) {
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	if CatalogSHAShort(sha) != "abcdef0" {
		t.Fatal(CatalogSHAShort(sha))
	}
	if CatalogSHAShort("abc") != "abc" {
		t.Fatal(CatalogSHAShort("abc"))
	}
}

func TestCatalogUpdateAvailable(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sidecar := map[string]any{"sha": sha, "pin": ""}
	if CatalogUpdateAvailable("", sidecar, sha) {
		t.Fatal("no install")
	}
	if CatalogUpdateAvailable(sha, sidecar, sha) {
		t.Fatal("at pin")
	}
	off := map[string]any{"sha": "cccccccccccccccccccccccccccccccccccccccc", "pin": ""}
	if !CatalogUpdateAvailable("cccccccccccccccccccccccccccccccccccccccc", off, sha) {
		t.Fatal("off pin")
	}
}

func TestCatalogTitles(t *testing.T) {
	got := CatalogTitles([]CatalogEntry{
		{Name: "testonly-a", Title: "Alpha"},
		{Name: "testonly-b", Title: ""},
		{Name: "testonly-c", Title: "  Gamma  "},
	})
	if len(got) != 2 || got["testonly-a"] != "Alpha" || got["testonly-c"] != "Gamma" {
		t.Fatalf("%#v", got)
	}
}
