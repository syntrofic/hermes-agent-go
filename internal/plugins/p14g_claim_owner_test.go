package plugins

import (
	"encoding/json"
	"testing"
	"time"
)

func TestParseClaimOwnerJSONShape(t *testing.T) {
	o, ok := ParseClaimOwnerJSON(`{"pid": 1234, "start": 100, "machine": "TESTONLY-boot", "image": "abc"}`)
	if !ok || o.PID != 1234 || o.Start != 100 || !o.HasStart || o.Machine != "TESTONLY-boot" || !o.HasImage || o.Image != "abc" {
		t.Fatalf("%+v ok=%v", o, ok)
	}
	if _, ok := ParseClaimOwnerJSON(`[]`); ok {
		t.Fatal("array")
	}
	if _, ok := ParseClaimOwnerJSON(`not-json`); ok {
		t.Fatal("bad")
	}
	// bare older claim shape still parses as object
	o, ok = ParseClaimOwnerJSON(`{"pid": 1}`)
	if !ok || o.HasStart || o.Machine != "" {
		t.Fatalf("%+v", o)
	}
	m := ClaimOwnerMap(9, 50, "host:TESTONLY", "img1")
	b, _ := json.Marshal(m)
	if string(b) == "" || m["machine"] != "host:TESTONLY" {
		t.Fatalf("%v", m)
	}
	m2 := ClaimOwnerMap(1, 2, "", "x")
	if m2["machine"] != nil {
		t.Fatal("empty machine → null")
	}
}

func TestOwnerAliveAndAbandonedReadonly(t *testing.T) {
	owner := &ClaimOwner{PID: 42, Start: 1000, HasStart: true, Machine: "TESTONLY-m", Image: "img-a", HasImage: true}
	ctx := ClaimOwnerContext{CurrentPID: 99, CurrentImage: "img-b", CurrentMachine: "TESTONLY-m", PidExists: true}
	live := 1000
	ctx.LiveStart = &live
	if a := OwnerAliveReadonly(owner, ctx); a == nil || !*a {
		t.Fatalf("live other pid %+v", a)
	}

	// wrong machine → unknown
	ctx.CurrentMachine = "other"
	if OwnerAliveReadonly(owner, ctx) != nil {
		t.Fatal("machine")
	}
	ctx.CurrentMachine = "TESTONLY-m"

	// pid reuse different start
	live2 := 2000
	ctx.LiveStart = &live2
	if a := OwnerAliveReadonly(owner, ctx); a == nil || *a {
		t.Fatal("reuse")
	}

	// dead pid
	ctx.LiveStart = &live
	ctx.PidExists = false
	if a := OwnerAliveReadonly(owner, ctx); a == nil || *a {
		t.Fatal("dead")
	}

	// same pid, foreign image (pre-exec) → false
	ctx.CurrentPID = 42
	ctx.PidExists = true
	ctx.CurrentImage = "img-b"
	if a := OwnerAliveReadonly(owner, ctx); a == nil || *a {
		t.Fatal("pre-exec")
	}

	// matching image continues to live checks
	ctx.CurrentImage = "img-a"
	if a := OwnerAliveReadonly(owner, ctx); a == nil || !*a {
		t.Fatal("self live")
	}

	now := time.Unix(10_000, 0).UTC()
	// unknown owner → age
	if !ClaimAbandonedReadonly(nil, ctx, now, now.Add(-3601*time.Second), 3600) {
		t.Fatal("stale nil owner")
	}
	aliveCtx := ClaimOwnerContext{CurrentPID: 99, CurrentImage: "x", CurrentMachine: "TESTONLY-m", LiveStart: &live, PidExists: true}
	if ClaimAbandonedReadonly(owner, aliveCtx, now, now.Add(-10*time.Hour), 3600) {
		t.Fatal("live never abandoned by age")
	}
}

func TestReleaseWouldUnlinkAndSlashDispatch(t *testing.T) {
	if !ReleaseWouldUnlink(nil, 1, "img") {
		t.Fatal("nil owner")
	}
	o := &ClaimOwner{PID: 7, HasImage: true, Image: "img"}
	if !ReleaseWouldUnlink(o, 7, "img") {
		t.Fatal("match")
	}
	o.Image = "other"
	if ReleaseWouldUnlink(o, 7, "img") {
		t.Fatal("foreign image keep")
	}
	if ReleaseWouldUnlink(o, 8, "other") {
		t.Fatal("other pid")
	}
	if !ClaimDirCreateFailedMeansRunAnyway() {
		t.Fatal("mkdir fail")
	}

	_, mut := PluginsSlashDispatch([]string{"update"}, false, 24)
	if !mut {
		t.Fatal("bare update mutates")
	}
	lines, mut := PluginsSlashDispatch([]string{"update", "x"}, false, 24)
	if mut || len(lines) != 1 {
		t.Fatalf("%v %v", lines, mut)
	}
	_, mut = PluginsSlashDispatch([]string{"auto-update", "on"}, false, 24)
	if !mut {
		t.Fatal("on mutates")
	}
	lines, mut = PluginsSlashDispatch([]string{"auto-update"}, true, 24)
	if mut || len(lines) != 1 {
		t.Fatalf("%v", lines)
	}
}
