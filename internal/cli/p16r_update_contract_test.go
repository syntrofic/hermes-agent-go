package cli

import (
	"strings"
	"testing"
)

func TestUpdateContractTypography(t *testing.T) {
	cb := CommitBuildRefuse()
	if cb.Code != "commit-build" || cb.UpdateCommand != "" ||
		cb.Message != CommitBuildRefuseMessage ||
		!strings.Contains(cb.Message, "doesn't get updates") {
		t.Fatalf("%+v", cb)
	}
	if !strings.Contains(DockerUpdateRefuseMessage, "doesn't apply inside the Docker container") ||
		!strings.Contains(DockerUpdateRefuseMessage, "docker pull nousresearch/hermes-agent:latest") {
		t.Fatal("docker message")
	}
	if RecommendedUpdateCommandForMethod("docker") != "docker pull nousresearch/hermes-agent:latest" {
		t.Fatal("docker cmd")
	}
	if RecommendedUpdateCommandForMethod("apt") != "pkg upgrade hermes-agent" {
		t.Fatal("apt cmd")
	}
	if RecommendedUpdateCommandForMethod("nix") != NixUpdateRefuseCommand ||
		!strings.Contains(NixUpdateRefuseCommand, "Nix source") {
		t.Fatal("nix cmd")
	}
	if RecommendedUpdateCommandForMethod("unknown") != "hermes update" {
		t.Fatal("default cmd")
	}

	inv := ImageMarkerInvalidRefuse("TESTONLY-bad-marker")
	if inv.Code != "image-marker-invalid" ||
		!strings.Contains(inv.Message, "TESTONLY-bad-marker") ||
		!strings.Contains(inv.Message, "image-managed") ||
		inv.UpdateCommand != RecommendedUpdateCommandForMethod("docker") {
		t.Fatalf("%+v", inv)
	}

	img := ImageMarkerRefuse("docker")
	if img.Code != "image-marker" || img.Message != DockerUpdateRefuseMessage {
		t.Fatalf("%+v", img)
	}

	desk := StewardRefuse(StewardDesktop)
	if desk.Code != StewardDesktop ||
		desk.UpdateCommand != "Manage updates from within the desktop app" ||
		!strings.Contains(desk.Message, "desktop app bundle") {
		t.Fatalf("%+v", desk)
	}
	nix := StewardRefuse(StewardNix)
	if nix.Code != StewardNix || nix.UpdateCommand != NixUpdateRefuseCommand ||
		!strings.Contains(nix.Message, "Nix store") {
		t.Fatalf("%+v", nix)
	}
	termux := SourceOnTermuxRefuse()
	if termux.Code != StewardAptTermux ||
		termux.UpdateCommand != SourceOnTermuxUpdateCommand ||
		!strings.Contains(termux.Message, "Termux") {
		t.Fatalf("%+v", termux)
	}
	fb := StewardUpdateMessage("TESTONLY-steward")
	if !strings.Contains(fb, "TESTONLY-steward") || !strings.Contains(fb, "managed by") {
		t.Fatalf("%q", fb)
	}

	detail := RefusalReceiptDetail(cb)
	if !strings.Contains(detail, "not updatable in place (commit-build)") ||
		!strings.Contains(detail, "doesn't get updates") {
		t.Fatalf("%q", detail)
	}
	detail2 := RefusalReceiptDetail(desk)
	if !strings.Contains(detail2, "use: Manage updates from within the desktop app") {
		t.Fatalf("%q", detail2)
	}
}

func TestPlanUpdateAdmission(t *testing.T) {
	r := PlanUpdateAdmission(true, false, false, "", "", "", false, "")
	if r == nil || r.Code != "commit-build" {
		t.Fatalf("%v", r)
	}
	r = PlanUpdateAdmission(false, true, false, "TESTONLY-err", "docker", "", false, "")
	if r == nil || r.Code != "image-marker-invalid" {
		t.Fatalf("%v", r)
	}
	r = PlanUpdateAdmission(false, true, true, "", "docker", "", false, "")
	if r == nil || r.Code != "image-marker" || r.Message != DockerUpdateRefuseMessage {
		t.Fatalf("%v", r)
	}
	r = PlanUpdateAdmission(false, false, false, "", "", "", true, "")
	if r == nil || r.Code != StewardAptTermux {
		t.Fatalf("termux %v", r)
	}
	r = PlanUpdateAdmission(false, false, false, "", "", StewardDesktop, false, "")
	if r == nil || r.Code != StewardDesktop {
		t.Fatalf("desktop %v", r)
	}
	r = PlanUpdateAdmission(false, false, false, "", "", "unknown", false, "docker")
	if r == nil || r.Code != "docker" {
		t.Fatalf("detect docker %v", r)
	}
	r = PlanUpdateAdmission(false, false, false, "", "", "", false, "git")
	if r != nil {
		t.Fatalf("eligible %v", r)
	}
	apt := DetectMethodRefuse("apt")
	if apt == nil || apt.Code != "apt" || apt.UpdateCommand != "pkg upgrade hermes-agent" {
		t.Fatalf("%v", apt)
	}
}

func TestHermesUpdateMutatorsStayExit70(t *testing.T) {
	oneshotHome(t)
	for _, args := range [][]string{
		{"update"},
		{"update", "--check"},
		{"update", "--plan"},
		{"update", "--yes"},
		{"update", "--force"},
	} {
		code, so, se := run(args...)
		if code == 70 {
			if so != "" || !strings.Contains(se, "not implemented yet in hermes-agent-go") {
				t.Fatalf("%v exit70 bad stderr=%q stdout=%q", args, se, so)
			}
			continue
		}
		if code == 2 && (strings.Contains(se, "unrecognized arguments") ||
			strings.Contains(se, "usage:") ||
			strings.Contains(se, "error:")) {
			continue
		}
		t.Fatalf("%v exit %d stdout=%q stderr=%q", args, code, so, se)
	}
}
