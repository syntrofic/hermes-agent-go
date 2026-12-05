package plugins

import "testing"

func TestPortableSlugParity(t *testing.T) {
	cases := map[string]string{
		"Team/QQBot":    "team-qqbot",
		"!!!":           "plugin",
		"Hello_World-1": "hello_world-1",
		"":              "plugin",
		"a/b c":         "a-b-c",
		"---":           "plugin",
		"Foo":           "foo",
	}
	for in, want := range cases {
		if got := PortableSlug(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestPortableDataNamespaceParity(t *testing.T) {
	cases := map[string]string{
		"Team/QQBot": "agent-plugin-team-qqbot-fbabe4c2",
		"!!!":        "agent-plugin-plugin-e84c538e",
		"":           "agent-plugin-plugin-e3b0c442",
		"demo":       "agent-plugin-demo-2a97516c",
		"Foo":        "agent-plugin-foo-1cbec737",
	}
	for in, want := range cases {
		if got := PortableDataNamespace(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestPortableMCPServerNameIgnoresKey(t *testing.T) {
	if got := PortableMCPServerName("ignored/key", "My Server!"); got != "my-server" {
		t.Fatalf("%q", got)
	}
	if got := PortableMCPServerName("x", "stdio_ok"); got != "stdio_ok" {
		t.Fatalf("%q", got)
	}
}

func TestDisplayAuthorParity(t *testing.T) {
	got := DisplayAuthor(map[string]any{"name": "Ada", "email": "a@test", "url": "https://x"})
	if got != "Ada, a@test, https://x" {
		t.Fatalf("%q", got)
	}
	if DisplayAuthor("plain") != "plain" {
		t.Fatal("plain")
	}
	if DisplayAuthor(nil) != "" {
		t.Fatal("nil")
	}
	if DisplayAuthor(map[string]any{"email": "only@test"}) != "only@test" {
		t.Fatal("email-only")
	}
	if DisplayAuthor(42) != "42" {
		t.Fatal("int")
	}
}

func TestTreeKeyAndSkippedDir(t *testing.T) {
	if TreeKey("gateway", "qqbot", "ignored") != "gateway/qqbot" {
		t.Fatal("prefaced")
	}
	if TreeKey("", "dir", "my-plugin") != "my-plugin" {
		t.Fatal("flat")
	}
	for _, name := range []string{"__pycache__", "__MACOSX__", ".claude-plugin", ".install-tmp", ".update-x"} {
		if !IsSkippedPluginDir(name) {
			t.Fatalf("should skip %q", name)
		}
	}
	if IsSkippedPluginDir("qqbot") {
		t.Fatal("real plugin dir")
	}
}
