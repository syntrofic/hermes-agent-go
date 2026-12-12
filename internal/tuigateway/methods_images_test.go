package tuigateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/store"
	"golang.org/x/sys/unix"
)

func imageFixture(t *testing.T, width int) ([]byte, string) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, width, 1))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestImageQueue(t *testing.T) {
	base, profile := setupToolsHome(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin) // Never run a host clipboard command.
	live := &liveSession{RuntimeID: mintRuntimeID(), ProfileHome: profile, CWD: base}
	sid := live.RuntimeID
	liveMu.Lock()
	liveByRuntime[sid] = live
	liveMu.Unlock()
	t.Cleanup(func() { liveMu.Lock(); defer liveMu.Unlock(); delete(liveByRuntime, sid) })
	data, encoded := imageFixture(t, 513)
	path := filepath.Join(base, "a test.png")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	call := func(m string, args ownerParams) ownerParams {
		t.Helper()
		args["session_id"] = sid
		return ownerRPC(t, Conn{}, m, args, "")
	}
	for i, raw := range []string{`'a test.png' explain`, `a\ test.png explain`, "file://" + strings.ReplaceAll(path, " ", "%20") + " explain", "a test.png explain"} {
		got := call("image.attach", ownerParams{"path": raw})
		if got["path"] != path || got["width"] != 513 || got["height"] != 1 || got["token_estimate"] != 170 || got["remainder"] != "explain" || got["text"] != "explain" || got["count"] != i+1 {
			t.Fatalf("%q: %#v", raw, got)
		}
	}
	if got := call("image.detach", ownerParams{"path": path}); got["detached"] != true || got["count"] != 0 {
		t.Fatal(got)
	}
	if got := call("image.detach", ownerParams{"path": path}); got["detached"] != false || got["count"] != 0 {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		method string
		args   ownerParams
		code   int
	}{
		{"image.attach", ownerParams{"path": "https://example.invalid/file.png"}, 4016},
		{"image.attach", ownerParams{"path": "file://host/a.png"}, 4016},
		{"image.attach_bytes", ownerParams{}, 4015},
		{"image.attach_bytes", ownerParams{"data": "not b64"}, 4017},
		{"image.attach_bytes", ownerParams{"data": encoded, "filename": "test.log"}, 4016},
	} {
		tc.args["session_id"] = sid
		got := HandleRequest(ownerParams{"method": tc.method, "params": tc.args, "id": 1}).(rpcResponse)
		if got.Error == nil || got.Error.Code != tc.code {
			t.Fatalf("%s: %+v", tc.method, got.Error)
		}
	}
	got := call("image.attach_bytes", ownerParams{"content_base64": "data:image/png;base64, " + encoded[:8] + "\n" + encoded[8:], "filename": "../../evade.PNG"})
	staged := got["path"].(string)
	if filepath.Dir(staged) != filepath.Join(profile, "images") || filepath.Ext(staged) != ".png" || got["bytes"] != len(data) || got["count"] != 1 {
		t.Fatal(got)
	}
	if st, err := os.Stat(staged); err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("staging permissions: %v %v", st, err)
	}
	if got := call("clipboard.paste", ownerParams{}); got["attached"] != false || got["message"] != "No image found in clipboard" {
		t.Fatal(got)
	}
	t.Setenv("FIXTURE", path)
	for program, script := range map[string]string{"pngpaste": `/bin/cat "$FIXTURE" > "$1"`, "xclip": `case "$*" in *TARGETS*) echo image/png ;; *) /bin/cat "$FIXTURE" ;; esac`} {
		if err := os.WriteFile(filepath.Join(bin, program), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := call("clipboard.paste", ownerParams{}); got["attached"] != true || got["count"] != 2 || got["width"] != 513 {
		t.Fatal(got)
	}
	call("image.attach", ownerParams{"path": path})
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	liveMu.Lock()
	defer liveMu.Unlock()
	if _, err := takeSessionImages(live); err == nil || len(live.AttachedImages) != 3 {
		t.Fatal("invalid image dropped other files")
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	images, err := takeSessionImages(live)
	if err != nil || len(images) != 3 || len(live.AttachedImages) != 0 || live.ImageCounter != 0 {
		t.Fatalf("drain: %v (%d images)", err, len(images))
	}
	for _, img := range images {
		if img.MIME != "image/png" || img.Base64 != encoded {
			t.Fatal("image changed")
		}
	}
}

func TestAuthorityImageUploadAndRetry(t *testing.T) {
	profile, _ := setupToolsHome(t)
	data, encoded := imageFixture(t, 1)
	_, other := imageFixture(t, 2)
	t.Setenv("OPENAI_API_KEY", "sk-test-only")
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		var req struct{ Messages []ownerParams }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) == 0 {
			t.Errorf("request: %v", err)
			return
		}
		msg := req.Messages[len(req.Messages)-1]
		want := []any{ownerParams{"type": "text", "text": "describe"}, ownerParams{"type": "image_url", "image_url": ownerParams{"url": "data:image/png;base64," + encoded}}}
		if msg["role"] != "user" || !reflect.DeepEqual(msg["content"], want) {
			t.Errorf("image request: %+v", msg)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("CUSTOM_BASE_URL", srv.URL)
	a, err := NewAuthority(context.Background(), profile, "tests")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	c := Conn{Authority: a}
	sid := ownerRPC(t, c, "session.create", ownerParams{"request_id": "create", "source": "tui", "model": "mock-model", "provider": "openai", "api_key": "sk-test-only", "base_url": srv.URL, "toolsets": []any{}, "cwd": profile}, "")["session_id"]
	upload := func(encoded string) ownerParams { return ownerParams{"session_id": sid, "data": encoded} }
	limited := c
	limited.OwnerCapabilities = map[string]bool{"session:read": true}
	ownerRPC(t, limited, "image.attach_bytes", upload(encoded), "permission_denied")
	limited.OwnerCapabilities = map[string]bool{"session:submit": true}
	foreign := Conn{Authority: a, peer: &ownerPeer{}}
	ownerRPC(t, foreign, "image.attach_bytes", upload(encoded), "permission_denied")
	ownerRPC(t, c, "image.attach_bytes", ownerParams{"session_id": sid, "profile": "not-mine", "data": encoded}, "profile_mismatch")
	ownerRPC(t, c, "image.attach_bytes", ownerParams{"session_id": sid, "filename": "x.svg", "data": encoded}, "invalid_params")
	ownerRPC(t, c, "image.attach", ownerParams{"session_id": sid, "path": "/file.png"}, "permission_denied")
	// Even if the authority dispatcher changes, tests must never touch the actual clipboard.
	t.Run("no-owner-clipboard", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		ownerRPC(t, c, "clipboard.paste", ownerParams{"session_id": sid}, "permission_denied")
	})
	stage := func(encoded string) string {
		t.Helper()
		got := ownerRPC(t, limited, "image.attach_bytes", upload(encoded), "")
		path := got["path"].(string)
		if filepath.Dir(path) != filepath.Join(profile, "cache", "images") || got["mime"] != "image/png" || got["attached"] != true || got["count"] != 1 {
			t.Fatal(got)
		}
		return path
	}
	path := stage(encoded)
	submit := func(path, reason string) ownerParams {
		t.Helper()
		return ownerRPC(t, c, "prompt.submit", ownerParams{"session_id": sid, "input_id": "msg", "text": "describe", "attachments": []any{ownerParams{"path": path, "mime": "image/png"}}}, reason)
	}
	submit(srv.URL+"/should-never-be-fetched", "invalid_params")
	receipt := submit(path, "")
	retry := submit(stage(encoded), "")
	if retry["admission_id"] != receipt["admission_id"] {
		t.Fatal("fresh filename created duplicate")
	}
	submit(stage(other), "admission_conflict")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(12 * time.Second)
	for {
		saved := ownerRPC(t, c, "prompt.receipt", ownerParams{"session_id": sid, "admission_id": receipt["admission_id"]}, "")
		if saved["status"] == "terminal" {
			if saved["outcome"] != "completed" || !reflect.DeepEqual(saved, submit(path, "")) {
				t.Fatalf("terminal retry after %d model calls: %v", n.Load(), saved)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no terminal receipt")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n.Load() != 1 {
		t.Fatalf("%d requests", n.Load())
	}
	db, err := store.Open(store.DefaultPath(profile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var payload string
	if err := db.SQL.QueryRow("SELECT payload_json FROM session_admissions WHERE admission_id=?", receipt["admission_id"]).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, encoded) || !strings.Contains(payload, fmt.Sprintf("%x", sha256.Sum256(data))) || !strings.Contains(payload, "image/png") {
		t.Fatalf("staging data in receipt or missing identity: %s", payload)
	}
}

func TestAdmissionImageBoundary(t *testing.T) {
	profile, _ := setupToolsHome(t)
	directory, err := openImageDirectory(profile, true, true)
	if err != nil {
		t.Fatal(err)
	}
	dir := directory.Name()
	defer directory.Close()
	data, _ := imageFixture(t, 1)
	create := func(dir string, data []byte) string {
		t.Helper()
		f, err := os.CreateTemp(dir, "test_*.png")
		if err != nil {
			t.Fatal(err)
		}
		path := f.Name()
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		err = os.WriteFile(path, data, 0600)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	outside := create(profile, data)
	symlink, hardlink, fifo := filepath.Join(dir, "alias.png"), filepath.Join(dir, "hard.png"), filepath.Join(dir, "fifo.png")
	if err := os.Symlink(outside, symlink); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, hardlink); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	path := create(dir, data)
	ref := func(path string) ownerParams { return ownerParams{"path": path, "mime": "image/png"} }
	many := make([]any, imageCountLimit+1)
	for i := range many {
		many[i] = ref(path)
	}
	cases := []any{
		"foo", []any{}, many, []any{ref("relative")}, []any{ref(dir + "/../images/" + filepath.Base(path))},
		[]any{ref(outside)}, []any{ref(hardlink)}, []any{ref(symlink)}, []any{ref(fifo)},
		[]any{ref(path), ref(path + ".missing")}, []any{ref(create(dir, []byte("invalid")))}, []any{ref(create(dir, data[:8]))},
		[]any{ownerParams{"path": path, "mime": "image/jpeg"}}, []any{ownerParams{"path": path, "mime": "image/svg+xml"}},
		[]any{ownerParams{"path": path, "mime": "image/png", "name": "file"}}, []any{ownerParams{"path": path}},
	}
	for i, raw := range cases {
		if _, _, reason := admissionImages(profile, raw, store.GatewayAdmission{}); reason != "invalid_params" {
			t.Fatalf("case %d accepted %+v", i, raw)
		}
	}
	if err := os.WriteFile(filepath.Join(profile, "config.yaml"), []byte(fmt.Sprintf("gateway:\n  max_inbound_media_bytes: %d\n", len(data))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, reason := admissionImages(profile, []any{ref(path)}, store.GatewayAdmission{}); reason != "" {
		t.Fatalf("limit inclusive: %s", reason)
	}
	if _, _, reason := admissionImages(profile, []any{ref(path), ref(path)}, store.GatewayAdmission{}); reason != "invalid_params" {
		t.Fatal("batch limit ignored")
	}
}

func TestImageDirectoryRace(t *testing.T) {
	profile, _ := setupToolsHome(t)
	dir, err := openImageDirectory(profile, true, true)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	original, other := filepath.Join(profile, "old"), t.TempDir()
	if err := os.Rename(dir.Name(), original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, dir.Name()); err != nil {
		t.Fatal(err)
	}
	path, err := stageImage(dir, ".png", []byte("test"))
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(original, filepath.Base(path))); err != nil || info.Size() != 4 {
		t.Fatalf("original image missing: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("staged write escaped authorized directory: %v", err)
	}
	if _, err := openImageDirectory(profile, true, true); err == nil {
		t.Fatal("followed swapped directory")
	}
	if _, err := openCachedImage(profile, "../../outside.png"); err == nil {
		t.Fatal("escaped cache")
	}
}

func TestImageQueueReplacedFile(t *testing.T) {
	dir := t.TempDir()
	data, _ := imageFixture(t, 1)
	original := filepath.Join(dir, "unchanged.png")
	path := filepath.Join(dir, "replaced.png")
	if err := os.WriteFile(original, data, 0600); err != nil {
		t.Fatal(err)
	}
	live := &liveSession{AttachedImages: []string{path}}
	if err := os.Symlink(original, path); err != nil {
		t.Fatal(err)
	}
	if _, err := takeSessionImages(live); err == nil {
		t.Fatal("followed a link substituted after attachment")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := takeSessionImages(live); err == nil {
		t.Fatal("read a FIFO substituted after attachment")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, imageUploadLimit+1); err != nil {
		t.Fatal(err)
	}
	if _, err := takeSessionImages(live); err == nil || !strings.Contains(err.Error(), "image too large") {
		t.Fatalf("large file accepted: %v", err)
	}
}
