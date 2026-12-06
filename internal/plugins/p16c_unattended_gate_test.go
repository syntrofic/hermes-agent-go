package plugins

import (
	"strings"
	"testing"
)

func TestPluginUpdateLockBusyTypography(t *testing.T) {
	if PluginUpdateLockWaitSeconds != 1.0 {
		t.Fatalf("wait: %v", PluginUpdateLockWaitSeconds)
	}
	if PluginUpdateLockBusyPhrase != "plugin update busy" {
		t.Fatal("phrase")
	}
	if PluginUpdateLockFileName("TESTONLY-p") != "TESTONLY-p.lock" {
		t.Fatal("filename")
	}
	rel := PluginUpdateLockRelPath("TESTONLY-p")
	if rel != "cache/plugin-update-locks/TESTONLY-p.lock" {
		t.Fatalf("rel: %q", rel)
	}
	err := PluginUpdateLockBusyError("TESTONLY-p")
	if !strings.Contains(err, "already being updated by another Hermes process") {
		t.Fatalf("busy: %q", err)
	}
	if !strings.Contains(err, "nothing was changed") {
		t.Fatalf("unchanged: %q", err)
	}
	if PlanPluginUpdateLockAdmit("TESTONLY-p", false) != "" {
		t.Fatal("admit")
	}
	if PlanPluginUpdateLockAdmit("TESTONLY-p", true) != err {
		t.Fatal("busy admit")
	}
	busyRes := DashboardUpdateBusyResult("TESTONLY-p")
	if busyRes["ok"] != false || busyRes["error"] != err {
		t.Fatalf("%#v", busyRes)
	}
	row := MapUnattendedApplyResult("TESTONLY-p", busyRes, "", "")
	if row.Status != "failed" || row.Detail != err {
		t.Fatalf("map busy: %+v", row)
	}
}

func TestPlanUnattendedGate(t *testing.T) {
	heldRec := map[string]any{
		"pinned":  true,
		"catalog": map[string]any{"name": "TESTONLY-p", "pin": ""},
	}
	held := PlanUnattendedGate("TESTONLY-p", heldRec)
	if held.Outcome != UnattendedGateHeld || !strings.Contains(held.Error, "held with --ref") {
		t.Fatalf("held: %+v", held)
	}
	ready := PlanUnattendedGate("TESTONLY-p", map[string]any{
		"pinned": false, "catalog": map[string]any{"name": "TESTONLY-p", "pin": "abc"},
	})
	if ready.Outcome != UnattendedGateReady || ready.Error != "" {
		t.Fatalf("ready: %+v", ready)
	}

	installed := map[string]map[string]struct{}{
		"tools": {"a": {}},
	}
	same := PlanUnattendedSurfaceGate("TESTONLY-p", installed, map[string]map[string]struct{}{
		"tools": {"a": {}},
	})
	if same.Outcome != UnattendedGateReady {
		t.Fatalf("same: %+v", same)
	}
	wide := PlanUnattendedSurfaceGate("TESTONLY-p", installed, map[string]map[string]struct{}{
		"tools": {"a": {}, "TESTONLY-new": {}},
	})
	if wide.Outcome != UnattendedGateWidening {
		t.Fatalf("wide: %+v", wide)
	}
	if !strings.Contains(wide.Error, "Updating 'TESTONLY-p' adds") || !strings.Contains(wide.Error, "Confirm to continue.") {
		t.Fatalf("wide msg: %q", wide.Error)
	}
		// sha empty → no " to <sha8>" suffix (official: f" to {sha[:8]}" only when sha)
	if strings.Contains(wide.Error, "Updating 'TESTONLY-p' to ") {
		t.Fatalf("empty sha should omit to-suffix: %q", wide.Error)
	}

	full := PlanUnattendedGateFull("TESTONLY-p", heldRec, installed, map[string]map[string]struct{}{
		"tools": {"TESTONLY-new": {}},
	}, true)
	if full.Outcome != UnattendedGateHeld {
		t.Fatalf("held short-circuit: %+v", full)
	}
	full2 := PlanUnattendedGateFull("TESTONLY-p", map[string]any{"pinned": false}, installed, map[string]map[string]struct{}{
		"tools": {"a": {}, "TESTONLY-new": {}},
	}, true)
	if full2.Outcome != UnattendedGateWidening {
		t.Fatalf("full wide: %+v", full2)
	}
	full3 := PlanUnattendedGateFull("TESTONLY-p", map[string]any{"pinned": false}, installed, nil, false)
	if full3.Outcome != UnattendedGateReady {
		t.Fatalf("skip surface: %+v", full3)
	}
}

func TestPlanPythonDependencySummary(t *testing.T) {
	var warns []string
	deps := PlanPythonDependencySummary([]string{"TESTONLY-req>=1", "other"}, true, "", &warns)
	if len(deps) != 2 || deps[0] != "TESTONLY-req>=1" || len(warns) != 0 {
		t.Fatalf("ok: %v warns=%v", deps, warns)
	}
	deps = PlanPythonDependencySummary([]string{"x"}, false, "TESTONLY-parse", &warns)
	if deps != nil || len(warns) != 1 {
		t.Fatalf("fail: %v warns=%v", deps, warns)
	}
	if warns[0] != "Could not read Python dependencies: TESTONLY-parse" {
		t.Fatalf("warn: %q", warns[0])
	}
	cat := DashboardUpdateCatalogOK("TESTONLY-inst", "deadbeef", false, deps, warns, nil)
	// deps nil from failed read
	if cat["python_dependencies"] == nil {
		// append of nil yields empty slice not nil in Go - check length
	}
	pd, _ := cat["python_dependencies"].([]string)
	if len(pd) != 0 {
		t.Fatalf("empty deps in catalog ok: %#v", pd)
	}
	w, _ := cat["warnings"].([]string)
	if len(w) != 1 || !strings.HasPrefix(w[0], "Could not read Python dependencies:") {
		t.Fatalf("warnings: %#v", w)
	}
}

func TestPlanServeBackendNotify(t *testing.T) {
	if PlanServeBackendNotify(true, 0, "", nil) != nil {
		t.Fatal("no backend")
	}
	httpFail := PlanServeBackendNotify(false, 503, "", nil)
	if httpFail["error"] != "HTTP 503" || httpFail["ok"] != false {
		t.Fatalf("http: %#v", httpFail)
	}
	if ServeBackendHTTPError(404) != "HTTP 404" {
		t.Fatal("404")
	}
	exc := PlanServeBackendNotify(false, 0, "TimeoutError", nil)
	if exc["error"] != "TimeoutError" {
		t.Fatalf("exc: %#v", exc)
	}
	if ServeBackendExceptionType("") != "Exception" {
		t.Fatal("default type")
	}
	invalid := PlanServeBackendNotify(false, 0, "", nil)
	if invalid["error"] != InvalidBackendActivationResponse() {
		t.Fatalf("invalid: %#v", invalid)
	}
	ok := PlanServeBackendNotify(false, 0, "", map[string]any{"ok": true, "activation": map[string]any{"name": "TESTONLY-p"}})
	if ok["ok"] != true {
		t.Fatalf("ok: %#v", ok)
	}
	// http wins over exception
	both := PlanServeBackendNotify(false, 500, "TimeoutError", nil)
	if both["error"] != "HTTP 500" {
		t.Fatalf("http precedence: %#v", both)
	}
}
