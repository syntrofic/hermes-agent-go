package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/browser"
)

func TestExecuteCodeEmptyTypography(t *testing.T) {
	env := p5env(t)
	for _, args := range []map[string]any{nil, {}, {"code": ""}, {"code": "   \n"}} {
		got := ExecuteCode(args, env)
		if asMap(t, got)["error"] != executeCodeEmptyError {
			t.Fatalf("empty typography: %s", got)
		}
		if _, ok := asMap(t, got)["success"]; ok {
			t.Fatalf("empty path must not set success: %s", got)
		}
		if strings.Contains(got, "is not implemented yet") {
			t.Fatalf("empty must not be unimplemented: %s", got)
		}
	}
}

func TestExecuteCodeIsolatedSuccessAndEnvScrub(t *testing.T) {
	env := p5env(t)
	// Marker in the session cwd must not appear in the child's isolated workdir listing.
	if err := os.WriteFile(filepath.Join(env.Cwd, "SESSION_MARKER.txt"), []byte("session"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_API_KEY", "TESTONLY-not-a-secret")
	t.Setenv("GH_TOKEN", "TESTONLY-not-a-secret")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "TESTONLY-not-a-secret")
	code := "import os\n" +
		"print('hello-p5f')\n" +
		"print('CWD=' + os.getcwd())\n" +
		"print('KEYS=' + ','.join(sorted(os.environ)))\n" +
		"print('LIST=' + ','.join(sorted(os.listdir('.'))))\n"
	got := ExecuteCode(map[string]any{"code": code}, env)
	m := asMap(t, got)
	if m["status"] != "success" {
		t.Fatalf("status: %s", got)
	}
	if m["exit_code"] != float64(0) {
		t.Fatalf("exit: %s", got)
	}
	if m["tool_calls_made"] != float64(0) {
		t.Fatalf("tool_calls: %s", got)
	}
	out, _ := m["output"].(string)
	if !strings.Contains(out, "hello-p5f") {
		t.Fatalf("stdout missing: %s", got)
	}
	if !strings.Contains(out, "hermes-exec-") {
		t.Fatalf("child cwd not isolated staging dir: %s", got)
	}
	if strings.Contains(out, "SESSION_MARKER") {
		t.Fatalf("child saw session cwd files: %s", got)
	}
	for _, secretName := range []string{"OPENAI_API_KEY", "GH_TOKEN", "AWS_SECRET_ACCESS_KEY"} {
		if strings.Contains(out, secretName) {
			t.Fatalf("secret env name leaked into child")
		}
	}
	if strings.Contains(out, "TESTONLY-not-a-secret") {
		t.Fatalf("secret env value leaked into child")
	}
	k, _ := m["kernel"].(map[string]any)
	if k["mode"] != "ephemeral" || k["reused"] != false {
		t.Fatalf("kernel: %s", got)
	}
}

func TestExecuteCodePythonErrorStatus(t *testing.T) {
	env := p5env(t)
	got := ExecuteCode(map[string]any{"code": "raise ValueError('TESTONLY-fixture')"}, env)
	m := asMap(t, got)
	if m["status"] != "error" {
		t.Fatalf("status: %s", got)
	}
	if m["exit_code"] != float64(1) {
		t.Fatalf("exit: %s", got)
	}
	err, _ := m["error"].(string)
	if !strings.Contains(err, "ValueError") {
		t.Fatalf("error typography: %s", got)
	}
}

func TestExecuteCodeTimeoutTypography(t *testing.T) {
	env := p5env(t)
	prev := executeCodeTimeoutSeconds
	executeCodeTimeoutSeconds = 1
	t.Cleanup(func() { executeCodeTimeoutSeconds = prev })
	got := ExecuteCode(map[string]any{"code": "import time\ntime.sleep(8)"}, env)
	m := asMap(t, got)
	if m["status"] != "timeout" {
		t.Fatalf("status: %s", got)
	}
	if m["exit_code"] != float64(-1) {
		t.Fatalf("exit: %s", got)
	}
	want := timeoutMessage(1)
	if m["error"] != want {
		t.Fatalf("error typography: %q want %q", m["error"], want)
	}
	out, _ := m["output"].(string)
	if !strings.HasPrefix(out, "⏰ ") || !strings.Contains(out, want) {
		t.Fatalf("timeout notice typography: %s", got)
	}
}

func TestExecuteCodeTruncationTypography(t *testing.T) {
	env := p5env(t)
	got := ExecuteCode(map[string]any{"code": "print('A'*60000, end='')"}, env)
	m := asMap(t, got)
	if m["status"] != "success" {
		t.Fatalf("status: %s", got)
	}
	if m["stdout_truncated"] != true {
		t.Fatalf("truncated flag: %s", got)
	}
	if m["stdout_bytes_total"] != float64(60000) || m["stdout_bytes_captured"] != float64(50000) || m["stdout_bytes_omitted"] != float64(10000) {
		t.Fatalf("byte counts: %s", got)
	}
	out, _ := m["output"].(string)
	notice := "\n\n... [OUTPUT TRUNCATED - 10,000 bytes omitted out of 60,000 total] ...\n\n"
	if !strings.Contains(out, notice) {
		t.Fatalf("notice typography: %s", got)
	}
	// 40% head / 60% tail of the 50_000 cap
	if !strings.HasPrefix(out, strings.Repeat("A", 20000)+notice) {
		t.Fatalf("head split")
	}
	if !strings.HasSuffix(out, notice+strings.Repeat("A", 30000)) {
		t.Fatalf("tail split")
	}
}

func TestBrowserExecOfficialErrorsAndPolicy(t *testing.T) {
	env := p5env(t)
	t.Setenv("HERMES_PYTHON", filepath.Join(env.HermesHome, "missing-python"))
	browser.DefaultManager.SetLive(env.HermesHome, "ws://127.0.0.1:9222/devtools/browser/remote")
	got := BrowserExec(map[string]any{"code": ""}, env)
	if asMap(t, got)["error"] != browserEmptyCode {
		t.Fatalf("empty typography: %s", got)
	}
	got = BrowserExec(map[string]any{"code": "new_tab('https://1.1.1.1/')", "session": "bad session!"}, env)
	wantSess := "Invalid session name " + pyRepr("bad session!") + ": use 1-64 letters, digits, dashes, or underscores (e.g. 'r7k2')."
	if asMap(t, got)["error"] != wantSess {
		t.Fatalf("session typography: %s", got)
	}

	got = BrowserExec(map[string]any{"code": `new_tab("http://169.254.169.254/latest/meta-data/")`}, env)
	if asMap(t, got)["error"] != browserMetadataURL {
		t.Fatalf("metadata typography: %s", got)
	}
	got = BrowserExec(map[string]any{"code": `new_tab("http://127.0.0.1:1/")`}, env)
	if asMap(t, got)["error"] != browserPrivateURL {
		t.Fatalf("private typography: %s", got)
	}
	got = BrowserExec(map[string]any{"code": `new_tab("https://1.1.1.1/?api_key=TESTONLY-not-a-secret")`}, env)
	if asMap(t, got)["error"] != browserSecretURL {
		t.Fatalf("secret typography: %s", got)
	}
	if strings.Contains(got, "TESTONLY-not-a-secret") {
		t.Fatalf("secret value leaked in error typography")
	}

	// Production path (no hook): official missing-harness typography after policy, not a fake page.
	got = BrowserExec(map[string]any{"code": `print(page_info())`}, env)
	if asMap(t, got)["error"] != browserMissingHarness {
		t.Fatalf("missing harness typography: %s", got)
	}
	if strings.Contains(got, "is not implemented yet") {
		t.Fatalf("should not be unimplemented after policy: %s", got)
	}
	got = BrowserExec(map[string]any{"code": `new_tab("http://127.0.0.1:3000/")`}, env)
	if asMap(t, got)["error"] != browserPrivateURL {
		t.Fatalf("an explicit CDP override must keep the private-page floor: %s", got)
	}
}

func TestBrowserExecHookAfterPolicy(t *testing.T) {
	env := p5env(t)
	var seenTimeout int
	var hookCalled bool
	browserExecHook = func(code, session string, timeoutS int) string {
		hookCalled = true
		seenTimeout = timeoutS
		return officialJSON(map[string]any{"ok": true, "session": session, "timeout_s": timeoutS})
	}
	t.Cleanup(func() { browserExecHook = nil })

	got := BrowserExec(map[string]any{"code": `new_tab("http://127.0.0.1/")`}, env)
	if hookCalled {
		t.Fatalf("hook must not run after a blocked URL")
	}
	if asMap(t, got)["error"] != browserPrivateURL {
		t.Fatalf("blocked before hook: %s", got)
	}

	got = BrowserExec(map[string]any{
		"code":      `new_tab("https://1.1.1.1/")`,
		"session":   "r7k2",
		"timeout_s": 1,
	}, env)
	if !hookCalled {
		t.Fatalf("hook should run after policy")
	}
	m := asMap(t, got)
	if m["ok"] != true || m["session"] != "r7k2" {
		t.Fatalf("hook result: %s", got)
	}
	if seenTimeout != 5 {
		t.Fatalf("timeout clamp low: %d", seenTimeout)
	}
	hookCalled = false
	_ = BrowserExec(map[string]any{"code": `print(1)`, "timeout_s": 99999}, env)
	if seenTimeout != 1800 {
		t.Fatalf("timeout clamp high: %d", seenTimeout)
	}
}

func TestVisionAnalyzeOfficialErrorsAndMock(t *testing.T) {
	env := p5env(t)
	got := VisionAnalyze(map[string]any{}, env)
	m := asMap(t, got)
	if m["error"] != visionImageURLRequired || m["success"] != false {
		t.Fatalf("required typography: %s", got)
	}

	got = VisionAnalyze(map[string]any{"image_url": "pic.png", "region": []any{1, 2, 3}}, env)
	if asMap(t, got)["error"] != visionInvalidRegion {
		t.Fatalf("region typography: %s", got)
	}
	got = VisionAnalyze(map[string]any{"image_url": "http://127.0.0.1/pic.png", "question": "what?"}, env)
	if asMap(t, got)["error"] != visionBlockedURL {
		t.Fatalf("private typography: %s", got)
	}
	got = VisionAnalyze(map[string]any{"image_url": "http://169.254.169.254/latest/meta-data/", "question": "what?"}, env)
	if asMap(t, got)["error"] != visionBlockedURL {
		t.Fatalf("metadata typography: %s", got)
	}
	got = VisionAnalyze(map[string]any{"image_url": "https://1.1.1.1/?api_key=TESTONLY-not-a-secret", "question": "what?"}, env)
	if asMap(t, got)["error"] != visionSecretURL {
		t.Fatalf("secret typography: %s", got)
	}
	if strings.Contains(got, "TESTONLY-not-a-secret") {
		t.Fatalf("secret value leaked")
	}

	got = VisionAnalyze(map[string]any{"image_url": "missing.png", "question": "what?"}, env)
	if asMap(t, got)["error"] != "media file not found: 'missing.png'" {
		t.Fatalf("missing typography: %s", got)
	}

	envPath := filepath.Join(env.HermesHome, ".env")
	if err := os.WriteFile(envPath, []byte("TESTONLY=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got = VisionAnalyze(map[string]any{"image_url": envPath, "question": "what?"}, env)
	err, _ := asMap(t, got)["error"].(string)
	if !strings.Contains(err, "is a secret-bearing environment file") {
		t.Fatalf("env typography: %s", got)
	}

	keyPath := filepath.Join(env.Home, ".ssh", "id_rsa")
	if err := os.WriteFile(keyPath, []byte("TESTONLY-not-a-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got = VisionAnalyze(map[string]any{"image_url": keyPath, "question": "what?"}, env)
	err, _ = asMap(t, got)["error"].(string)
	if !strings.Contains(err, "is a protected system/credential file.") {
		t.Fatalf("ssh typography: %s", got)
	}

	got = VisionAnalyze(map[string]any{"image_url": "data:image/png,not-base64", "question": "what?"}, env)
	if asMap(t, got)["error"] != visionDataNotBase64 {
		t.Fatalf("data typography: %s", got)
	}

	got = VisionAnalyze(map[string]any{"image_url": "ftp://1.1.1.1/a.png", "question": "what?"}, env)
	if asMap(t, got)["error"] != visionUnsupportedScheme {
		t.Fatalf("scheme typography: %s", got)
	}

	// No hook, policy passed: explicit no-backend error, never a fake caption.
	got = VisionAnalyze(map[string]any{"image_url": "data:image/png;base64,AA==", "question": "what?"}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "No vision provider configured") {
		t.Fatalf("no backend typography: %s", got)
	}

	var hookURL string
	visionAnalyzeHook = func(imageURL, question string, region []int) string {
		hookURL = imageURL
		return officialJSON(map[string]any{"success": true, "analysis": "mock-vision", "question": question})
	}
	t.Cleanup(func() { visionAnalyzeHook = nil })

	// Hook must not run on a blocked URL.
	_ = VisionAnalyze(map[string]any{"image_url": "http://127.0.0.1/pic.png", "question": "what?"}, env)
	if hookURL != "" {
		t.Fatalf("hook ran on blocked URL")
	}

	img := filepath.Join(env.Cwd, "pic.bin")
	if err := os.WriteFile(img, []byte("not-a-real-image"), 0o600); err != nil {
		t.Fatal(err)
	}
	got = VisionAnalyze(map[string]any{"image_url": "pic.bin", "question": ""}, env)
	if asMap(t, got)["analysis"] != "mock-vision" {
		t.Fatalf("local hook: %s", got)
	}
	got = VisionAnalyze(map[string]any{"image_url": "https://1.1.1.1/pic.png", "question": "describe"}, env)
	if asMap(t, got)["analysis"] != "mock-vision" || hookURL != "https://1.1.1.1/pic.png" {
		t.Fatalf("http hook after policy (no fetch): %s", got)
	}
}

func TestDelegateTaskOfficialValidation(t *testing.T) {
	env := p5env(t)
	got := DelegateTask(map[string]any{}, env)
	if asMap(t, got)["error"] != delegateNoTasks {
		t.Fatalf("no tasks typography: %s", got)
	}
	if _, ok := asMap(t, got)["success"]; ok {
		t.Fatalf("official tool_error has no success field: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"context": "x"}}}, env)
	if asMap(t, got)["error"] != "Task 0 is missing a 'goal'." {
		t.Fatalf("missing goal typography: %s", got)
	}
	got = DelegateTask(map[string]any{"tasks": []any{"not-an-object"}}, env)
	if asMap(t, got)["error"] != "Task 0 must be an object, got str." {
		t.Fatalf("object typography: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"goal": "TODO"}}}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Task 0 has a placeholder goal ('TODO').") {
		t.Fatalf("placeholder typography: %s", got)
	}
	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"goal": "Implement <feature_name> now"}}}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "unexpanded template marker ('<feature_name>')") {
		t.Fatalf("template typography: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": []any{
		map[string]any{"goal": "short"},
		map[string]any{"goal": "This one is long enough to pass."},
	}}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "Task 0 goal is too short ('short').") {
		t.Fatalf("short typography: %s", got)
	}

	// A single short goal is allowed; without SubagentRunner official refuses parent context.
	got = DelegateTask(map[string]any{"goal": "Fix tests"}, env)
	if asMap(t, got)["error"] != "delegate_task requires a parent agent context." {
		t.Fatalf("valid legacy goal without runner: %s", got)
	}
	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"goal": "Fix tests"}}}, env)
	if asMap(t, got)["error"] != "delegate_task requires a parent agent context." {
		t.Fatalf("valid one-entry batch without runner: %s", got)
	}

	var many []any
	for i := 0; i < 11; i++ {
		many = append(many, map[string]any{"goal": "Do a specific self-contained job number ok."})
	}
	got = DelegateTask(map[string]any{"tasks": many}, env)
	if asMap(t, got)["error"] != "Too many tasks: 11 provided, but max_concurrent_children is 10. Either reduce the task count, split into multiple delegate_task calls, or increase delegation.max_concurrent_children in config.yaml." {
		t.Fatalf("max typography: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"goal": "Analyze this screenshot carefully.", "images": 1}}}, env)
	if asMap(t, got)["error"] != "Task 0 'images' must be an array of local file paths or http(s) URLs." {
		t.Fatalf("images type typography: %s", got)
	}
	var imgs []any
	for i := 0; i < 9; i++ {
		imgs = append(imgs, "pic.png")
	}
	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{"goal": "Analyze these screenshots carefully.", "images": imgs}}}, env)
	if asMap(t, got)["error"] != "Task 0 has 9 images; the per-task limit is 8. Trim to the images the child actually needs to see." {
		t.Fatalf("images cap typography: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{
		"goal": "Analyze this screenshot carefully.", "images": []any{"http://127.0.0.1/pic.png"},
	}}}, env)
	if !strings.Contains(asMap(t, got)["error"].(string), "image is blocked: unsafe or private URL.") {
		t.Fatalf("image ssrf typography: %s", got)
	}

	got = DelegateTask(map[string]any{"tasks": "not-json"}, env)
	if !strings.HasPrefix(asMap(t, got)["error"].(string), "tasks must be a JSON array of task objects; received a string that could not be parsed as JSON (") {
		t.Fatalf("json string typography: %s", got)
	}

	// Valid payload without runner never invents a child summary.
	got = DelegateTask(map[string]any{"tasks": []any{map[string]any{
		"goal": "Write a concise summary of the repository layout.", "context": "Go port.",
	}}}, env)
	if asMap(t, got)["error"] != "delegate_task requires a parent agent context." {
		t.Fatalf("valid spawn without runner: %s", got)
	}
}

func TestDelegateTaskSpawnWithRunner(t *testing.T) {
	env := p5env(t)
	env.SubagentRunner = func(ctx context.Context, task SubagentTask) SubagentResult {
		if task.Goal == "" {
			t.Fatal("empty goal")
		}
		return SubagentResult{
			Summary: "TESTONLY-child-summary for " + task.Goal, Status: "completed",
			ExitReason: "completed", APICalls: 1, DurationSeconds: 0.01, Model: "test-model",
		}
	}
	got := DelegateTask(map[string]any{"tasks": []any{map[string]any{
		"goal": "Write a concise summary of the repository layout.", "context": "Go port.",
	}}}, env)
	m := asMap(t, got)
	if m["error"] != nil {
		t.Fatalf("unexpected error: %s", got)
	}
	results, ok := m["results"].([]any)
	if !ok || len(results) != 1 {
		t.Fatalf("results: %s", got)
	}
	entry := results[0].(map[string]any)
	if entry["status"] != "completed" || !strings.Contains(fmt.Sprint(entry["summary"]), "TESTONLY-child-summary") {
		t.Fatalf("entry=%v", entry)
	}
}

func TestDispatchP5fTools(t *testing.T) {
	env := p5env(t)
	if got := Dispatch("execute_code", `{}`, env); asMap(t, got)["error"] != executeCodeEmptyError {
		t.Fatalf("dispatch execute_code: %s", got)
	}
	if got := Dispatch("browser_exec", `{}`, env); asMap(t, got)["error"] != browserEmptyCode {
		t.Fatalf("dispatch browser_exec: %s", got)
	}
	if got := Dispatch("vision_analyze", `{}`, env); asMap(t, got)["error"] != visionImageURLRequired {
		t.Fatalf("dispatch vision_analyze: %s", got)
	}
	if got := Dispatch("delegate_task", `{}`, env); asMap(t, got)["error"] != delegateNoTasks {
		t.Fatalf("dispatch delegate_task: %s", got)
	}
	got := Dispatch("delegate_task", `{"goal":"Fix the tests"}`, env)
	if asMap(t, got)["error"] != "delegate_task requires a parent agent context." {
		t.Fatalf("valid delegate without runner: %s", got)
	}
}
