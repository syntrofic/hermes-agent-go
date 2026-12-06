package plugins

import (
	"strings"
	"testing"
)

func TestNormalizeExactRevision(t *testing.T) {
	ok, err := NormalizeExactRevision("ABCDEF0123456789ABCDEF0123456789ABCDEF01")
	if err != "" || ok != "abcdef0123456789abcdef0123456789abcdef01" {
		t.Fatalf("ok=%q err=%q", ok, err)
	}
	_, err = NormalizeExactRevision("short")
	if err != RefMustBeFullCommitSHAError() {
		t.Fatalf("%q", err)
	}
	_, err = NormalizeExactRevision("abcdef0123456789abcdef0123456789abcdef0g") // 40 but non-hex
	if err != RefMustBeFullCommitSHAError() {
		t.Fatalf("non-hex: %q", err)
	}
	_, err = NormalizeExactRevision("")
	if err != RefMustBeFullCommitSHAError() {
		t.Fatalf("empty: %q", err)
	}
}

func TestCheckoutExactRefuseTypography(t *testing.T) {
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	fetch := GitCommitCouldNotBeFetchedPrefix(sha)
	if !strings.HasPrefix(fetch, "Git commit '"+sha+"' could not be fetched:\n") {
		t.Fatalf("%q", fetch)
	}
	co := GitCheckoutOfCommitFailedPrefix(sha)
	if !strings.HasPrefix(co, "Git checkout of commit '"+sha+"' failed:\n") {
		t.Fatalf("%q", co)
	}
	to := GitCommitVerbTimedOutError("fetch", sha, DefaultCloneTimeoutSeconds)
	if !strings.Contains(to, "Git fetch of commit '"+sha+"' timed out after") ||
		!strings.Contains(to, CloneTimeoutHint) {
		t.Fatalf("%q", to)
	}
	mis := CheckedOutRevisionMismatchError("1111111111111111111111111111111111111111", sha)
	if !strings.Contains(mis, "does not match requested commit") ||
		!strings.Contains(mis, sha) {
		t.Fatalf("%q", mis)
	}
	if CouldNotEnableSparseCheckoutPrefix() != "Could not enable sparse checkout:\n" {
		t.Fatal("sparse")
	}
	cl := GitCloneTimedOutError(120)
	if !strings.Contains(cl, "Git clone timed out after 120 seconds.") ||
		!strings.Contains(cl, CloneTimeoutHint) {
		t.Fatalf("%q", cl)
	}
	sub := GitSubdirCheckoutTimedOutError(90)
	if !strings.Contains(sub, "Git checkout timed out after 90 seconds.") {
		t.Fatalf("%q", sub)
	}
}

func TestCloneFailureAndMetadataRefuse(t *testing.T) {
	// CloneFailureMessage already in git_url_resolve.go (P13q); pin TESTONLY URL shape only.
	msg := CloneFailureMessage("https://example.invalid/TESTONLY-repo.git", "TESTONLY-git-error")
	if !strings.Contains(msg, "Could not download the plugin from https://example.invalid/TESTONLY-repo.git.") ||
		!strings.Contains(msg, "`hermes plugins search`") ||
		!strings.Contains(msg, "Details: TESTONLY-git-error") {
		t.Fatalf("%q", msg)
	}
	meta := CouldNotReadPluginInstallMetadataError("TESTONLY-os-error")
	if meta != "Could not read plugin install metadata: TESTONLY-os-error" {
		t.Fatalf("%q", meta)
	}
	if PluginInstallMetadataMustBeJSONObjectError() != "Plugin install metadata must be a JSON object." {
		t.Fatal("json object")
	}
}

func TestPlanCheckoutExactVerify(t *testing.T) {
	sha := "abcdef0123456789abcdef0123456789abcdef01"
	ok := PlanCheckoutExactVerify(sha, sha, sha)
	if ok.Outcome != CheckoutExactMatch || ok.Message != "" {
		t.Fatalf("%+v", ok)
	}
	// peel miss: resolved empty → compare against requested
	ok2 := PlanCheckoutExactVerify(sha, sha, "")
	if ok2.Outcome != CheckoutExactMatch {
		t.Fatalf("peel miss match: %+v", ok2)
	}
	bad := PlanCheckoutExactVerify("1111111111111111111111111111111111111111", sha, sha)
	if bad.Outcome != CheckoutExactMismatch ||
		bad.Message != CheckedOutRevisionMismatchError("1111111111111111111111111111111111111111", sha) {
		t.Fatalf("%+v", bad)
	}
	// resolved differs from requested (tag peel): compare against resolved
	peeled := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	ok3 := PlanCheckoutExactVerify(peeled, sha, peeled)
	if ok3.Outcome != CheckoutExactMatch {
		t.Fatalf("peeled match: %+v", ok3)
	}
	bad2 := PlanCheckoutExactVerify(sha, sha, peeled)
	if bad2.Outcome != CheckoutExactMismatch {
		t.Fatalf("peeled mismatch: %+v", bad2)
	}
}
