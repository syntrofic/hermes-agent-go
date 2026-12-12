package cron

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCronProfileWorkerChild(t *testing.T) {
	if os.Getenv("HERMES_SESSION_SOURCE") != "cron" || os.Getenv("HERMES_CRON_SESSION") != "1" {
		return
	}
	os.Exit(ExecuteClaimed(context.Background(), os.Stdin, os.Stdout))
}
func TestCronProfileWorker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("HERMES_HOME", home)
	t.Setenv("HERMES_TEST_LAUNCH_SECRET", "forbidden")
	dir := filepath.Join(home, "profiles", "office")
	if e := os.MkdirAll(filepath.Join(dir, "scripts"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "scripts", "hello.sh"), []byte("printf 'worker-%s' \"$HERMES_TEST_LAUNCH_SECRET\""), 0600); e != nil {
		t.Fatal(e)
	}
	store := NewStore(dir)
	job, e := store.Create(CreateOpts{Schedule: "every 2h", Script: "hello.sh", NoAgent: true})
	if e != nil {
		t.Fatal(e)
	}
	data, _ := marshalJob(job)
	if status := ExecuteClaimed(context.Background(), bytes.NewReader(data), &bytes.Buffer{}); status == 0 {
		t.Fatal("accepted inactive claim")
	}
	result, e := store.Trigger(context.Background(), job.ID, ProfileRunner{Home: dir, childArgs: []string{"-test.run=^TestCronProfileWorkerChild$"}})
	if e != nil || !result.Success {
		t.Fatalf("%+v %v", result, e)
	}
	docs, e := filepath.Glob(filepath.Join(dir, "cron", "output", job.ID, "*.md"))
	if e != nil || len(docs) != 1 {
		t.Fatalf("%v %v", docs, e)
	}
	text, e := os.ReadFile(docs[0])
	if e != nil || !strings.Contains(string(text), "worker-") || strings.Contains(string(text), "forbidden") {
		t.Fatalf("%s %v", text, e)
	}
}
