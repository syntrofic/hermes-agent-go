package tools

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/sys/unix"
)

type testVisionTransport func(*http.Request) (*http.Response, error)

func (f testVisionTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func visionFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func TestVisionSourceCropAndEmptyRetry(t *testing.T) {
	env := p5env(t)
	t.Setenv("TERMINAL_ENV", "local")
	imageData := visionFixture(t)
	path := filepath.Join(env.Cwd, "test image.png")
	if err := os.WriteFile(path, imageData, 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{"test image.png", "file://" + strings.ReplaceAll(path, " ", "%20"), "data:text/plain;base64," + base64.StdEncoding.EncodeToString(imageData)} {
		calls := 0
		env.Vision = func(prompt, mime, encoded string) (string, error) {
			calls++
			if !strings.HasSuffix(prompt, "\n\nwhat?") || mime != "image/png" {
				t.Fatalf("wrong prompt or mime: %s %s", prompt, mime)
			}
			data, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			r, _, _, _ := decoded.At(0, 0).RGBA()
			if decoded.Bounds() != image.Rect(0, 0, 3, 1) || r != 65535 {
				t.Fatalf("incorrect crop %v, red=%d", decoded.Bounds(), r)
			}
			if calls == 1 {
				return "", nil
			}
			return "red", nil
		}
		a := map[string]any{"image_url": source, "question": "what?", "region": []any{1., 1., 30., 2.}}
		got := asMap(t, VisionAnalyze(a, env))
		if calls != 2 || got["success"] != true || !strings.HasSuffix(got["analysis"].(string), "] red") || !strings.Contains(got["scale_note"].(string), "offset (1, 1)") {
			t.Fatal(got)
		}
		a["region"] = []any{8, 2, 9, 4}
		got = asMap(t, VisionAnalyze(a, env))
		if calls != 2 || got["success"] != false || !strings.Contains(got["error"].(string), "image is 4x3 px") {
			t.Fatal(got)
		}
	}
	var b bytes.Buffer
	if err := bmp.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 1))); err != nil {
		t.Fatal(err)
	}
	normalized, err := prepareVisionImage(b.Bytes(), nil)
	if err != nil || normalized.mime != "image/png" {
		t.Fatalf("BMP normalization: %v", err)
	}
}

func TestVisionUnsafeSources(t *testing.T) {
	env := p5env(t)
	env.Vision = func(string, string, string) (string, error) {
		t.Fatal("unsafe source reached the provider")
		return "", nil
	}
	t.Setenv("TERMINAL_ENV", "local")
	for _, source := range []string{"file://not-local/etc/passwd", "data:image/png;base64,AA==", "http://user:pass@1.1.1.1", "file://localhost/not-found.jpg"} {
		if got := asMap(t, VisionAnalyze(map[string]any{"image_url": source}, env)); got["success"] != false {
			t.Fatal(got)
		}
	}
	fifo := filepath.Join(env.Cwd, "fifo.png")
	if err := unix.Mkfifo(fifo, 0600); err != nil {
		t.Fatal(err)
	}
	if got := asMap(t, VisionAnalyze(map[string]any{"image_url": fifo}, env)); got["success"] != false {
		t.Fatal(got)
	}
	path := filepath.Join(env.Cwd, "host.png")
	if err := os.WriteFile(path, visionFixture(t), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TERMINAL_ENV", "docker")
	if got := asMap(t, VisionAnalyze(map[string]any{"image_url": path}, env)); got["success"] != false {
		t.Fatal(got)
	}
	cache := filepath.Join(env.HermesHome, "cache", "images")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(cache, "alias.png")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if got := asMap(t, VisionAnalyze(map[string]any{"image_url": alias}, env)); got["success"] != false {
		t.Fatal(got)
	}
	t.Setenv("TERMINAL_ENV", "local")
	if err := os.Truncate(path, visionHostLimit+1); err != nil {
		t.Fatal(err)
	}
	if got := asMap(t, VisionAnalyze(map[string]any{"image_url": path}, env)); got["success"] != false || !strings.Contains(got["error"].(string), "size limit") {
		t.Fatal(got)
	}
}

func TestVisionDownloadPolicy(t *testing.T) {
	env := p5env(t)
	if err := os.WriteFile(filepath.Join(env.HermesHome, "config.yaml"), []byte("security:\n  website_blocklist:\n    enabled: true\n    domains: [news.test, '*.example.test']\n    shared_files: [blocked.txt]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.HermesHome, "blocked.txt"), []byte("# Test\nhttps://www.shared.test/path\n8.8.8.8\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, domain := range []string{"news.test", "sub.news.test", "sub.example.test", "shared.test"} {
		if msg := websiteBlockReason("https://"+domain+"/x", env); msg == "" {
			t.Errorf("unblocked %s", domain)
		}
	}
	if msg := websiteBlockReason("https://example.test", env); msg != "" {
		t.Fatal(msg)
	}
	for _, dest := range []string{"http://127.0.0.1/a", "http://169.254.169.254/", "https://8.8.8.8/image", "https://1.1.1.1/image?api_key=credential"} {
		calls := 0
		tr := testVisionTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{dest}}, Body: http.NoBody, Request: r}, nil
		})
		if _, err := fetchVisionImage("https://1.1.1.1/start", env, tr); err == nil || calls != 1 || strings.Contains(err.Error(), "credential") {
			t.Fatalf("%d requests, %v", calls, err)
		}
	}
	data := visionFixture(t)
	calls := 0
	tr := testVisionTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls < 3 {
			return &http.Response{StatusCode: 503, Body: http.NoBody, Request: r}, nil
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Request: r}, nil
	})
	if got, err := fetchVisionImage("https://1.1.1.1/start", env, tr); err != nil || !bytes.Equal(got, data) || calls != 3 {
		t.Fatalf("retry failed: %d %v", calls, err)
	}
}

func TestVisionScaleDisclosure(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 384, 192))
	for i := range img.Pix {
		img.Pix[i] = byte(i*13 + i/17)
	}
	var raw bytes.Buffer
	if err := png.Encode(&raw, img); err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareVisionImage(raw.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	scaled, err := resizeVisionImage(prepared, 1)
	if err != nil || scaled.width >= 384 || !strings.Contains(scaled.note, "Image downscaled from 384x192") {
		t.Fatalf("resize %dx%d %s %v", scaled.width, scaled.height, scaled.note, err)
	}
}
