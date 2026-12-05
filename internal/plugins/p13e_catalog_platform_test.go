package plugins

import "testing"

func TestNormalizedPlatformsAliases(t *testing.T) {
	got := NormalizedPlatforms([]string{"Windows", "macos", "linux", " win32 "})
	for _, want := range []string{"win32", "darwin", "linux"} {
		if !got[want] {
			t.Fatalf("missing %s in %#v", want, got)
		}
	}
}

func TestCatalogPlatformErrorEmptyMeansAll(t *testing.T) {
	testCatalogOSFamily = func() string { return "freebsd" }
	t.Cleanup(func() { testCatalogOSFamily = nil })
	if CatalogPlatformError(CatalogEntry{Name: "testonly-x"}) != "" {
		t.Fatal("empty platforms must be available everywhere")
	}
}

func TestCatalogPlatformErrorAvailable(t *testing.T) {
	testCatalogOSFamily = func() string { return "linux" }
	t.Cleanup(func() { testCatalogOSFamily = nil })
	e := CatalogEntry{Name: "testonly-x", Platforms: []string{"linux", "darwin"}}
	if CatalogPlatformError(e) != "" {
		t.Fatal(CatalogPlatformError(e))
	}
	// alias form
	e.Platforms = []string{"Windows"}
	testCatalogOSFamily = func() string { return "win32" }
	if CatalogPlatformError(e) != "" {
		t.Fatal(CatalogPlatformError(e))
	}
}

func TestCatalogPlatformErrorUnavailableTypography(t *testing.T) {
	testCatalogOSFamily = func() string { return "linux" }
	t.Cleanup(func() { testCatalogOSFamily = nil })
	e := CatalogEntry{Name: "testonly-win", Platforms: []string{"win32", "Windows"}}
	want := "Plugin 'testonly-win' is unavailable on linux; supported platforms: win32, Windows."
	if got := CatalogPlatformError(e); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
