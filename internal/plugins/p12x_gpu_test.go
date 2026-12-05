package plugins

import (
	"strings"
	"testing"
)

func TestRequiresGPUMustBeNvidia(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"requires": map[string]any{"gpu": "amd"},
	})
	if err == nil || !strings.Contains(err.Error(), "requires.gpu must be one of ['nvidia']") {
		t.Fatalf("got %v", err)
	}
}

func TestRequiresGPUNvidiaOK(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"requires": map[string]any{"gpu": "nvidia"},
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRequiresUnknownKeys(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"requires": map[string]any{"gpu": "nvidia", "extra": true},
	})
	if err == nil || !strings.Contains(err.Error(), "requires has unknown keys ['extra']") {
		t.Fatalf("got %v", err)
	}
}

func TestRequiresAppMustBeBoolean(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"requires": map[string]any{"app": "yes"},
	})
	if err == nil || !strings.Contains(err.Error(), "requires.app must be a boolean") {
		t.Fatalf("got %v", err)
	}
}

func TestRequiresAppTrueNeedsAppBlock(t *testing.T) {
	err := validatePortableServerDeclaration("worker", map[string]any{
		"requires": map[string]any{"app": true},
	})
	if err == nil || !strings.Contains(err.Error(), "requires.app is true but the declaration has no 'app' block") {
		t.Fatalf("got %v", err)
	}
}

func TestGpuLabelParity(t *testing.T) {
	if gpuLabel("nvidia") != "an NVIDIA GPU" {
		t.Fatal(gpuLabel("nvidia"))
	}
	if gpuLabel("") != "a supported GPU" {
		t.Fatal(gpuLabel(""))
	}
}

func TestAvailabilityGPUOnlyDefaultUnknownPasses(t *testing.T) {
	// Production hostGPUClass is unknown → passes → no_requirements.
	raw := map[string]any{"requires": map[string]any{"gpu": "nvidia"}}
	got := availabilityFor(raw, "linux")
	if got.state != "no_requirements" {
		t.Fatalf("got %+v", got)
	}
}

func TestAvailabilityGPUUnsupportedWithFixtureClass(t *testing.T) {
	testHostGPUClass = func() string { return "intel" }
	t.Cleanup(func() { testHostGPUClass = nil })
	raw := map[string]any{"requires": map[string]any{"gpu": "nvidia"}}
	got := availabilityFor(raw, "win32")
	if got.state != "unsupported_gpu" {
		t.Fatalf("got %+v", got)
	}
	detail := formatAvailDetail(got)
	if detail != "unsupported_gpu" {
		t.Fatalf("detail %q", detail)
	}
}

func TestAvailabilityGPUNvidiaFixturePasses(t *testing.T) {
	testHostGPUClass = func() string { return "nvidia" }
	t.Cleanup(func() { testHostGPUClass = nil })
	raw := map[string]any{"requires": map[string]any{"gpu": "nvidia"}}
	got := availabilityFor(raw, "linux")
	if got.state != "no_requirements" {
		t.Fatalf("got %+v", got)
	}
}

func TestAvailabilityOSGateBeforeGPU(t *testing.T) {
	testHostGPUClass = func() string {
		t.Fatal("OS gate must not read GPU")
		return "nvidia"
	}
	t.Cleanup(func() { testHostGPUClass = nil })
	raw := map[string]any{
		"app": map[string]any{
			"win32": map[string]any{
				"presence": "executable",
				"location": "C:/TESTONLY/x.exe",
			},
		},
		"requires": map[string]any{"app": true, "gpu": "nvidia"},
	}
	got := availabilityFor(raw, "darwin")
	if got.state != "unsupported_os" {
		t.Fatalf("got %+v", got)
	}
}
