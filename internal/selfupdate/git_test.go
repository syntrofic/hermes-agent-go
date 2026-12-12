package selfupdate

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const mod = "module github.com/syntrofic/hermes-agent-go\n\ngo 1.23\n"

func TestStagedSourceUpdate(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	origin := filepath.Join(root, "origin")
	work := filepath.Join(root, "app")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(origin, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(dir string, args ...string) string {
		t.Helper()
		out, err := git(ctx, dir, args...)
		if err != nil {
			t.Fatalf("%v %v", args, err)
		}
		return out
	}
	run(origin, "init", "-b", "main")
	run(origin, "config", "user.email", "test@example.invalid")
	run(origin, "config", "user.name", "Fixture")
	write(filepath.Join(origin, "go.mod"), mod)
	write(filepath.Join(origin, ".gitignore"), "/dist/\n")
	commit := func(body string) {
		t.Helper()
		write(filepath.Join(origin, "cmd/hermes/main.go"), body)
		run(origin, "add", ".")
		run(origin, "commit", "-m", "test build")
	}
	body := `package main
import "fmt"
func main(){fmt.Println("Hermes Agent vfixture")}`
	commit(body)
	run(root, "clone", "--no-local", origin, work)
	exe := filepath.Join(work, "dist", "hermes")
	write(exe, "original")
	i := Detect(exe)
	if !i.Git || i.Kind() != "git" {
		t.Fatal(i)
	}
	check := func() Candidate {
		t.Helper()
		c, err := i.Check(ctx, "", "main")
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	unchanged := check()
	if unchanged.Before != unchanged.After {
		t.Fatal(unchanged)
	}
	commit("package main\nbroken\n")
	broken := check()
	if err := i.Apply(ctx, broken, Options{}); err == nil || !strings.Contains(err.Error(), "build failed") {
		t.Fatal(err)
	}
	commit(body + "\n// new\n")
	if err := i.Apply(ctx, broken, Options{}); err == nil || !strings.Contains(err.Error(), "upstream changed") {
		t.Fatal(err)
	}
	target := check()
	write(filepath.Join(work, "pending.txt"), "unsaved")
	if err := i.Apply(ctx, target, Options{}); err == nil || !strings.Contains(err.Error(), "local changes") {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(work, "pending.txt")); err != nil {
		t.Fatal(err)
	}
	if run(work, "rev-parse", "HEAD") != target.Before {
		t.Fatal("HEAD moved")
	}
	if b, _ := os.ReadFile(exe); string(b) != "original" {
		t.Fatal("failed update replaced executable")
	}
	var backed bool
	if err := i.Apply(ctx, target, Options{Snapshot: func() error { backed = true; return nil }}); err != nil {
		t.Fatal(err)
	}
	if !backed || run(work, "rev-parse", "HEAD") != target.After {
		t.Fatal("failed to activate update")
	}
	if b, _ := os.ReadFile(exe + ".previous"); string(b) != "original" {
		t.Fatal("no retained binary")
	}
	if b, err := exec.Command(exe, "--version").Output(); err != nil || string(b) != "Hermes Agent vfixture\n" {
		t.Fatal(err)
	}
	run(origin, "tag", "v1.0.0")
	run(origin, "tag", "v1.0.1-canary.1")
	if c, err := i.Check(ctx, "", "stable"); err != nil || c.Ref != "refs/tags/v1.0.0" {
		t.Fatal(c, err)
	}
}
func TestUpdateChannel(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "config.yaml")
	i := Install{Root: root}
	for _, name := range []string{"", "A", "con", "a--b", "../bad", "com5", strings.Repeat("a", 33)} {
		if err := i.SetChannel(cfg, name); err == nil {
			t.Fatal(name)
		}
	}
	if err := os.WriteFile(cfg, []byte("# keep note\nmodel: mymodel\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := i.SetChannel(cfg, "stable"); err != nil {
		t.Fatal(err)
	}
	if name, err := i.Channel(cfg); err != nil || name != "stable" {
		t.Fatal(name, err)
	}
	b, _ := os.ReadFile(cfg)
	if !strings.Contains(string(b), "# keep note") || !strings.Contains(string(b), "model: mymodel") {
		t.Fatal(string(b))
	}
	if err := os.WriteFile(cfg, []byte("update: leave-me\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := i.SetChannel(cfg, "main"); err == nil {
		t.Fatal("overwrote scalar")
	}
	if b, _ := os.ReadFile(cfg); string(b) != "update: leave-me\n" {
		t.Fatal(string(b))
	}
}
