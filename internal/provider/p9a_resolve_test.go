package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

func isolateResolve(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", filepath.Join(root, "uh"))
	if err := os.MkdirAll(filepath.Join(root, "uh"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{
		"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENROUTER_API_KEY", "OPENROUTER_BASE_URL",
		"CUSTOM_BASE_URL", "HERMES_INFERENCE_PROVIDER", "HERMES_INFERENCE_MODEL",
		"DEEPSEEK_API_KEY", "DEEPSEEK_BASE_URL", "ANTHROPIC_API_KEY",
		"GOOGLE_API_KEY", "GEMINI_API_KEY",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	if home.Dir() != root {
		t.Fatalf("HERMES_HOME %s", home.Dir())
	}
	return root
}

func writeModel(t *testing.T, root, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "config.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestNormalizeAliases(t *testing.T) {
	isolateResolve(t)
	if got := Normalize("OR"); got != "openrouter" {
		t.Fatalf("or alias: %q", got)
	}
	if got := Normalize("google-gemini"); got != "gemini" {
		t.Fatalf("gemini alias: %q", got)
	}
	if got := Normalize("claude"); got != "anthropic" {
		t.Fatalf("claude alias: %q", got)
	}
	if got := Normalize("ollama"); got != "custom" {
		t.Fatalf("ollama alias: %q", got)
	}
	// Typed "openai" is a direct alias at runtime, not OpenRouter.
	if got := Normalize("openai"); got != "openai" {
		t.Fatalf("openai must not normalize to openrouter, got %q", got)
	}
}

func TestOpenRouterKeyAndDefaultURL(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model:\n  default: fixture-or-model\n  provider: openrouter\n")
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-openrouter-key-0001")
	rt, err := Resolve(Input{})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Provider != "openrouter" || rt.APIMode != APIModeChat || rt.BaseURL != OpenRouterBaseURL {
		t.Fatalf("runtime %+v", rt)
	}
	if rt.Model != "fixture-or-model" || rt.APIKey != "TESTONLY-openrouter-key-0001" {
		t.Fatalf("model/key %+v", rt)
	}
	if rt.Headers["HTTP-Referer"] != "https://hermes-agent.nousresearch.com" || rt.Headers["X-Title"] != "Hermes Agent" {
		t.Fatalf("headers %v", rt.Headers)
	}
}

func TestOpenRouterMissingKeyTypography(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model:\n  default: fixture-or-model\n  provider: openrouter\n")
	_, err := Resolve(Input{})
	if err == nil || ErrorCode(err) != CodeMissingKey {
		t.Fatalf("err %v", err)
	}
	if err.Error() != "No usable credentials found for provider 'openrouter'. Set OPENROUTER_API_KEY." {
		t.Fatalf("typography %q", err.Error())
	}
}

func TestAutoWithoutKeyIsOfficialNoLLM(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	_, err := Resolve(Input{})
	if err == nil || err.Error() != MsgNoLLM {
		t.Fatalf("err %v", err)
	}
	if ErrorCode(err) != CodeMissingKey {
		t.Fatalf("code %q", ErrorCode(err))
	}
}

func TestDeepSeekRequestShapeFields(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model:\n  default: deepseek-chat\n  provider: deepseek\n")
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY-deepseek-key-0001")
	rt, err := Resolve(Input{})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Provider != "deepseek" || rt.BaseURL != "https://api.deepseek.com/v1" || rt.APIMode != APIModeChat {
		t.Fatalf("runtime %+v", rt)
	}
	if rt.APIKey != "TESTONLY-deepseek-key-0001" {
		t.Fatal("key mismatch")
	}
}

func TestExplicitBaseURLAndModelFlags(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model:\n  default: cfg-model\n  provider: deepseek\n")
	t.Setenv("DEEPSEEK_API_KEY", "TESTONLY-deepseek-key-0001")
	rt, err := Resolve(Input{
		Model:   "flag-model",
		BaseURL: "http://127.0.0.1:18080/v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Model != "flag-model" || rt.BaseURL != "http://127.0.0.1:18080/v1" {
		t.Fatalf("flags not honored: %+v", rt)
	}
}

func TestCustomEndpointDoesNotReceiveOpenRouterKey(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-openrouter-key-0001")
	t.Setenv("CUSTOM_BASE_URL", "http://127.0.0.1:18080/v1")
	rt, err := Resolve(Input{Requested: "auto"})
	// auto + a non-OpenRouter URL must not use OPENROUTER_API_KEY. With no other
	// key, official typography is "No LLM provider configured" (no request is sent).
	if err == nil && rt.APIKey == "TESTONLY-openrouter-key-0001" {
		t.Fatal("OPENROUTER_API_KEY leaked to a custom endpoint")
	}
	if err != nil && err.Error() != MsgNoLLM {
		t.Fatalf("err %v", err)
	}
	rt, err = Resolve(Input{Requested: "custom"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Provider != "custom" || rt.APIKey != NoKeyPlaceholder || rt.APIKey == "TESTONLY-openrouter-key-0001" {
		t.Fatalf("custom must be keyless placeholder, got %+v", rt)
	}
	if rt.BaseURL != "http://127.0.0.1:18080/v1" {
		t.Fatalf("base %q", rt.BaseURL)
	}
}

func TestOpenAIKeyHostGating(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	t.Setenv("OPENAI_API_KEY", "TESTONLY-openai-key-0001")
	t.Setenv("CUSTOM_BASE_URL", "http://127.0.0.1:18080/v1")
	rt, err := Resolve(Input{})
	if err != nil && err.Error() != MsgNoLLM {
		t.Fatal(err)
	}
	if err == nil && rt.APIKey == "TESTONLY-openai-key-0001" {
		t.Fatal("OPENAI_API_KEY sent to an unbound custom host")
	}

	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:18080/v1")
	rt, err = Resolve(Input{})
	if err != nil {
		t.Fatal(err)
	}
	if rt.APIKey != "TESTONLY-openai-key-0001" {
		t.Fatalf("bound OPENAI_API_KEY should be sent, got %q", "redacted")
	}
}

func TestOpenAIDirectAliasUsesOpenAIBaseURL(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	t.Setenv("OPENAI_API_KEY", "TESTONLY-openai-key-0001")
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:18080/v1")
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-openrouter-key-0001")
	rt, err := Resolve(Input{Requested: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Provider != "custom" || rt.BaseURL != "http://127.0.0.1:18080/v1" {
		t.Fatalf("openai alias runtime %+v", rt)
	}
	if rt.APIKey != "TESTONLY-openai-key-0001" {
		t.Fatal("wrong key for openai alias")
	}
	if rt.APIMode != APIModeChat {
		t.Fatalf("proxy should stay chat_completions, got %s", rt.APIMode)
	}
}

func TestOfficialOpenAIHostResolvesResponses(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	t.Setenv("OPENAI_API_KEY", "TESTONLY-openai-key-0001")
	rt, err := Resolve(Input{Requested: "openai"})
	if err != nil {
		t.Fatalf("err %v", err)
	}
	if rt.BaseURL != OpenAIAPIBaseURL || rt.APIMode != APIModeResponses {
		t.Fatalf("runtime %+v", rt)
	}
	if rt.APIKey != "TESTONLY-openai-key-0001" {
		t.Fatal("wrong key")
	}
}

func TestOfficialOpenAIHostMissingKeyTypography(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	rt, err := Resolve(Input{Requested: "openai"})
	if err == nil || ErrorCode(err) != CodeMissingKey {
		t.Fatalf("err %v rt=%+v", err, rt)
	}
	if !strings.Contains(err.Error(), "No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.") {
		t.Fatalf("typography %q", err.Error())
	}
}

func TestAnthropicAndGeminiAreNotChatCompletionsSends(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	t.Setenv("ANTHROPIC_API_KEY", "TESTONLY-anthropic-key-0001")
	rt, err := Resolve(Input{Requested: "anthropic"})
	if err != nil || rt.APIMode != APIModeAnthropic {
		t.Fatalf("anthropic err=%v rt=%+v", err, rt)
	}
	if rt.BaseURL != "https://api.anthropic.com" || rt.APIKey != "TESTONLY-anthropic-key-0001" {
		t.Fatalf("anthropic resolve %+v", rt)
	}

	os.Unsetenv("ANTHROPIC_API_KEY")
	t.Setenv("GOOGLE_API_KEY", "TESTONLY-google-key-0001")
	rt, err = Resolve(Input{Requested: "gemini"})
	if err != nil || rt.Native != "gemini" || rt.APIMode != APIModeChat {
		t.Fatalf("gemini err=%v rt=%+v", err, rt)
	}
	if rt.BaseURL != "https://generativelanguage.googleapis.com/v1beta" || rt.APIKey != "TESTONLY-google-key-0001" {
		t.Fatalf("gemini resolve %+v", rt)
	}
}

func TestOAuthProvidersAreNotPretendLoggedIn(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	for _, name := range []string{"nous", "openai-codex", "qwen-oauth", "xai-oauth", "minimax-oauth", "vertex"} {
		_, err := Resolve(Input{Requested: name})
		if err == nil || ErrorCode(err) != CodeOAuth {
			t.Fatalf("%s: %v", name, err)
		}
		// Without auth.json credentials, resolve must refuse — never invent a fake login.
		msg := err.Error()
		if strings.Contains(msg, "not logged") || strings.Contains(msg, "not found") ||
			strings.Contains(msg, "No xAI") || strings.Contains(msg, "missing") ||
			strings.Contains(msg, "not implemented") {
			continue
		}
		t.Fatalf("%s typography %q", name, msg)
	}
}

func TestLocalAliasMissingEndpointTypography(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model: fixture-model\n")
	_, err := Resolve(Input{Requested: "ollama"})
	if err == nil || ErrorCode(err) != CodeMissingBaseURL {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(err.Error(), "provider 'ollama' has no endpoint configured") {
		t.Fatalf("typography %q", err.Error())
	}
	if strings.Contains(err.Error(), "openrouter.ai/api") {
		t.Fatal("must not name a live endpoint as the destination")
	}
}

func TestNoModelTypography(t *testing.T) {
	isolateResolve(t)
	_, err := Resolve(Input{})
	if err == nil || ErrorCode(err) != CodeMissingModel || err.Error() != MsgNoModel {
		t.Fatalf("err %v", err)
	}
}

func TestHostMatchIsNotSubstring(t *testing.T) {
	if HostMatches("https://api.openai.com.attacker.test/v1", "api.openai.com") {
		t.Fatal("lookalike host matched")
	}
	if HostMatches("https://proxy.test/api.openai.com/v1", "api.openai.com") {
		t.Fatal("path spoof matched")
	}
	if !HostMatches("https://api.openai.com/v1", "api.openai.com") {
		t.Fatal("canonical host missed")
	}
	if !HostMatches("https://eu.openrouter.ai/api/v1", "openrouter.ai") {
		t.Fatal("subdomain missed")
	}
}

func TestHasUsableSecretPlaceholders(t *testing.T) {
	if HasUsableSecret("***") || HasUsableSecret("sk-xxxxxxxx") || HasUsableSecret("ab") {
		t.Fatal("placeholder accepted")
	}
	if !HasUsableSecret("TESTONLY-openrouter-key-0001") {
		t.Fatal("fixture rejected")
	}
}

func TestPreferDotenvOverProcess(t *testing.T) {
	root := isolateResolve(t)
	writeModel(t, root, "model:\n  default: fixture-or-model\n  provider: openrouter\n")
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("OPENROUTER_API_KEY=TESTONLY-from-dotenv-0001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENROUTER_API_KEY", "TESTONLY-from-process-0001")
	rt, err := Resolve(Input{})
	if err != nil {
		t.Fatal(err)
	}
	if rt.APIKey != "TESTONLY-from-dotenv-0001" {
		t.Fatalf("dotenv should win, got a different key")
	}
}
