package plugins

import (
	"reflect"
	"strings"
	"testing"
)

func TestClonePluginRepoArgsAndAutostash(t *testing.T) {
	if PluginUpdateAutostashMessage != "hermes-plugin-update-autostash" {
		t.Fatal("autostash msg")
	}
	push := AutostashPushArgs()
	wantPush := []string{"stash", "push", "--include-untracked", "-m", "hermes-plugin-update-autostash"}
	if !reflect.DeepEqual(push, wantPush) {
		t.Fatalf("%v", push)
	}

	plain := ClonePluginRepoArgs("https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest", "", "")
	if !reflect.DeepEqual(plain, []string{
		"clone", "--depth", "1", "https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest",
	}) {
		t.Fatalf("%v", plain)
	}
	rev := ClonePluginRepoArgs("https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest", "abcdef0123456789abcdef0123456789abcdef01", "")
	if !reflect.DeepEqual(rev, []string{
		"clone", "--depth", "1", "--no-checkout",
		"https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest",
	}) {
		t.Fatalf("rev %v", rev)
	}
	sub := ClonePluginRepoArgs("https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest", "", "TESTONLY-plugins")
	if !reflect.DeepEqual(sub, []string{
		"clone", "--depth", "1", "--filter=blob:none", "--no-checkout",
		"https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest",
	}) {
		t.Fatalf("sub %v", sub)
	}
	both := ClonePluginRepoArgs("https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "TESTONLY-x")
	if !reflect.DeepEqual(both, []string{
		"clone", "--depth", "1", "--filter=blob:none", "--no-checkout",
		"https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-dest",
	}) {
		t.Fatalf("both %v", both)
	}
}

func TestPlanClonePluginRepoArgs(t *testing.T) {
	miss := PlanClonePluginRepoArgs(false, "https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-d", "", "")
	if miss.Outcome != CloneRepoGitMissing || miss.Message != GitNotInstalledOrNotInPATH() || miss.Args != nil {
		t.Fatalf("%+v", miss)
	}
	ok := PlanClonePluginRepoArgs(true, "https://example.invalid/TESTONLY.git", "/tmp/TESTONLY-d", "", "TESTONLY-sub")
	if ok.Outcome != CloneRepoWouldClone || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
	if !strings.Contains(strings.Join(ok.Args, " "), "--filter=blob:none") ||
		!strings.Contains(strings.Join(ok.Args, " "), "--no-checkout") {
		t.Fatalf("%v", ok.Args)
	}
}
