package voice

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func TestFormatStatusDefaults(t *testing.T) {
	out := FormatStatus(StatusInput{STTEnabled: true})
	wantBits := []string{
		"Voice Mode Status",
		"  Mode:      OFF",
		"  TTS:       OFF",
		"  Recording: no",
		"  Record key: Ctrl+B",
		"  Requirements:",
		"    " + AudioCaptureDetail,
		"    " + sttMissingDetail,
	}
	for _, w := range wantBits {
		if !strings.Contains(out, w) {
			t.Fatalf("missing %q in %q", w, out)
		}
	}
	if strings.Contains(out, "password") || strings.Contains(out, "sk-") {
		t.Fatalf("must not leak secrets")
	}
}

func TestFormatStatusOnAndDisabledSTT(t *testing.T) {
	out := FormatStatus(StatusInput{
		Mode: true, TTS: true, Recording: true,
		RecordKey: "alt+space", STTEnabled: false,
	})
	if !strings.Contains(out, "  Mode:      ON") || !strings.Contains(out, "  TTS:       ON") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "  Recording: YES") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, "  Record key: Alt+Space") {
		t.Fatalf("%q", out)
	}
	if !strings.Contains(out, sttDisabledDetail) {
		t.Fatalf("%q", out)
	}
}

func TestFormatStatusExplicitNativeSTT(t *testing.T) {
	out := FormatStatus(StatusInput{
		STTEnabled: true, STTProvider: "openai", STTExplicit: true,
	})
	if !strings.Contains(out, "STT provider: OK (OpenAI)") {
		t.Fatalf("%q", out)
	}
}

func TestNormalizeAndFormatRecordKey(t *testing.T) {
	if NormalizeRecordKey("ctrl+b") != "c-b" {
		t.Fatalf("%q", NormalizeRecordKey("ctrl+b"))
	}
	if FormatRecordKeyForStatus("ctrl+b") != "Ctrl+B" {
		t.Fatalf("%q", FormatRecordKeyForStatus("ctrl+b"))
	}
	if FormatRecordKeyForStatus("not-a-chord") != "Ctrl+B" {
		t.Fatalf("fallback %q", FormatRecordKeyForStatus("not-a-chord"))
	}
	if FormatRecordKeyForStatus("ctrl+c") != "Ctrl+B" { // reserved
		t.Fatalf("reserved %q", FormatRecordKeyForStatus("ctrl+c"))
	}
}

func TestSTTFromConfig(t *testing.T) {
	cfg := pyval.NewMap()
	stt := pyval.NewMap()
	stt.Set("enabled", false)
	stt.Set("provider", "groq")
	cfg.Set("stt", stt)
	en, prov, exp := STTFromConfig(cfg)
	if en || prov != "groq" || !exp {
		t.Fatalf("%v %q %v", en, prov, exp)
	}
}

func TestRecordKeyFromConfig(t *testing.T) {
	cfg := pyval.NewMap()
	v := pyval.NewMap()
	v.Set("record_key", "alt+v")
	cfg.Set("voice", v)
	if RecordKeyFromConfig(cfg) != "alt+v" {
		t.Fatalf("%q", RecordKeyFromConfig(cfg))
	}
	cfg.Set("voice", true) // malformed scalar
	if RecordKeyFromConfig(cfg) != "" {
		t.Fatalf("malformed must be empty")
	}
}
