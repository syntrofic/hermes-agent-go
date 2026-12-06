package plugins

import (
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestLoadPackHTTPSViaHTTPTest(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	body := "name: httppack\nplugins:\n  - repo: owner/repo\n    ref: " + sha + "\n"
	s := httpxtest.New(t)
	s.Handle("GET", "/pack.yaml", httpxtest.Text(200, body))
	httpsURL := "https://pack.test/pack.yaml"
	SetPackFetchURLRewriteForTest(func(u string) string {
		if u == httpsURL {
			return s.URL + "/pack.yaml"
		}
		return u
	})
	t.Cleanup(func() { SetPackFetchURLRewriteForTest(nil) })

	pack, err := LoadPack(httpsURL)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Name != "httppack" || len(pack.Plugins) != 1 {
		t.Fatalf("%#v", pack)
	}
}

func TestLoadPackHTTPSHTTPError(t *testing.T) {
	s := httpxtest.New(t)
	s.Handle("GET", "/missing", httpxtest.Status(404))
	httpsURL := "https://pack.test/missing"
	SetPackFetchURLRewriteForTest(func(u string) string {
		if strings.HasPrefix(u, "https://pack.test") {
			return s.URL + strings.TrimPrefix(u, "https://pack.test")
		}
		return u
	})
	t.Cleanup(func() { SetPackFetchURLRewriteForTest(nil) })
	_, err := LoadPack(httpsURL)
	if err == nil || !strings.Contains(err.Error(), "Could not fetch pack from") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadPackHTTPSTooLarge(t *testing.T) {
	s := httpxtest.New(t)
	big := strings.Repeat("a", MaxPackBytes+10)
	s.Handle("GET", "/big.yaml", httpxtest.Text(200, big))
	httpsURL := "https://pack.test/big.yaml"
	SetPackFetchURLRewriteForTest(func(u string) string {
		if u == httpsURL {
			return s.URL + "/big.yaml"
		}
		return u
	})
	t.Cleanup(func() { SetPackFetchURLRewriteForTest(nil) })
	_, err := LoadPack(httpsURL)
	if err == nil {
		t.Fatal("expected size error")
	}
	// Cap may trip in transport or post-read; either official message is fine.
	msg := err.Error()
	if !strings.Contains(msg, "1 MiB") && !strings.Contains(msg, "Could not fetch pack") {
		t.Fatalf("%q", msg)
	}
}

func TestLoadPackRefusesHTTPScheme(t *testing.T) {
	_, err := LoadPack("http://example.invalid/pack.yaml")
	if err == nil || !strings.Contains(err.Error(), "Pack URLs must use https://") {
		t.Fatalf("%v", err)
	}
}
