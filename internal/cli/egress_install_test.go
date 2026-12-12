package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/egress"
)

func TestEgressInstallOffline(t *testing.T) {
	dir := gatewayHome(t)
	t.Setenv("HERMES_RUNTIME_DIR", filepath.Join(dir, "tools"))
	t.Setenv("PATH", dir)
	t.Setenv("TESTONLY_UNRELATED", "hidden")
	oldPin, oldDownload := ironPinJSON, ironDownload
	t.Cleanup(func() { ironPinJSON, ironDownload = oldPin, oldDownload })
	dest, pins := ironArtifacts()
	if len(pins) == 0 {
		t.Skip("platform has no iron-proxy pin")
	}
	if len(pins) != 4 {
		t.Fatal("incomplete provenance pins")
	}
	var archive bytes.Buffer
	zip := gzip.NewWriter(&archive)
	tw := tar.NewWriter(zip)
	fake := []byte("#!/bin/sh\n[ -z \"$TESTONLY_UNRELATED\" ] || exit 1\n[ \"$1\" = --version ] && echo 'iron-proxy TESTONLY'\n")
	if err := tw.WriteHeader(&tar.Header{Name: "iron-proxy", Mode: 0700, Size: int64(len(fake))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(fake); err != nil {
		t.Fatal(err)
	}
	if tw.Close() != nil || zip.Close() != nil {
		t.Fatal("archive closed incorrectly")
	}
	sum := sha256.Sum256(archive.Bytes())
	raw := map[string][]byte{
		pins[0].URL: archive.Bytes(),
		pins[1].URL: []byte(hex.EncodeToString(sum[:]) + "  " + filepath.Base(pins[0].URL) + "\n"),
		pins[2].URL: []byte("testonly-signature"),
		pins[3].URL: []byte("testonly-key"),
	}
	count := 0
	ironDownload = func(url string, dst io.Writer) error {
		count++
		data, ok := raw[url]
		if !ok {
			t.Fatal("not pinned")
		}
		_, err := dst.Write(data)
		return err
	}
	if rc, o, _ := run("egress", "install"); rc != 1 || !strings.Contains(o, "checksum mismatch") {
		t.Fatal("unverified installation")
	}
	for _, pin := range pins {
		hash := sha256.Sum256(raw[pin.URL])
		ironPinJSON = bytes.ReplaceAll(ironPinJSON, []byte(pin.SHA256), []byte(hex.EncodeToString(hash[:])))
	}
	if !json.Valid(ironPinJSON) {
		t.Fatal("invalid test pins")
	}
	gpg := filepath.Join(dir, "gpg")
	if err := os.WriteFile(gpg, []byte("#!/bin/sh\ncase \"$*\" in *--verify*) exit 1;; *) exit 0;; esac\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if rc, o, _ := run("egress", "install"); rc != 1 || !strings.Contains(o, "signature verification failed") || installedIronProxy() != "" {
		t.Fatal("signature rejection ignored")
	}
	if err := os.WriteFile(gpg, []byte("#!/bin/sh\n[ -z \"$TESTONLY_UNRELATED\" ]\n"), 0700); err != nil {
		t.Fatal(err)
	}
	count = 0
	for _, args := range [][]string{{"egress", "install"}, {"egress", "install"}, {"egress", "install", "--force"}} {
		if rc, o, e := run(args...); rc != 0 || e != "" || !strings.Contains(o, "iron-proxy TESTONLY") {
			t.Fatalf("unexpected install %d %q %q", rc, o, e)
		}
	}
	if count != 8 || egress.FindIronProxy() != dest {
		t.Fatal("package installation or reuse failed")
	}
	raw[pins[3].URL] = []byte("wrong")
	if rc, _, _ := run("egress", "install", "--force"); rc != 1 {
		t.Fatal("key tamper accepted")
	}
	if data, err := os.ReadFile(dest); err != nil || !bytes.Equal(fake, data) {
		t.Fatal("failed repair damaged installed binary")
	}
}
