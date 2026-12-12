package cli

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/egress"
)

//go:embed egress_iron_pin.json
var ironPinJSON []byte

var ironDownload = downloadCUA

func init() {
	Register("egress install", cmdEgressInstall)
	egress.PMInstalled = installedIronProxy
	egress.PMEnsure = installIronProxy
}

func ironArtifacts() (string, []cuaArtifact) {
	var pin struct {
		Version   string
		Artifacts map[string][]cuaArtifact
	}
	_ = json.Unmarshal(ironPinJSON, &pin)
	target := runtime.GOOS + "-" + strings.ReplaceAll(runtime.GOARCH, "amd64", "x64")
	if muslBuild() {
		target += "-musl"
	}
	return filepath.Join(packageStoreRoot(), "iron-proxy-"+pin.Version, "iron-proxy"), pin.Artifacts[target]
}

func installedIronProxy() string {
	binary, _ := ironArtifacts()
	st, err := os.Lstat(binary)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 {
		return ""
	}
	return binary
}

func cmdEgressInstall(c *Ctx) int {
	con := console{c.Stdout}
	binary := installedIronProxy()
	if boolArg(c, "force") || binary == "" {
		var err error
		binary, err = egress.InstallIronProxy()
		if err != nil {
			con.print("[red]✗ install failed:[/red] " + consoleSafe(err.Error()))
			con.print("  Manual install: https://github.com/ironsh/iron-proxy/releases")
			return 1
		}
	}
	con.print("[green]✓[/green] installed " + consoleSafe(binary) + "  " + consoleSafe(cmp.Or(egress.Version(binary), "(version unknown)")))
	return 0
}

// All four artifacts are pinned by upstream pm/lock.json. Check the archive
// name and hash against the signed release checksum list before extracting.
func installIronProxy() (string, error) {
	dest, pins := ironArtifacts()
	if len(pins) != 4 {
		return "", errors.New("no pinned iron-proxy release for this platform")
	}
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(dir, ".install-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	paths := make([]string, len(pins))
	for i, pin := range pins {
		paths[i] = filepath.Join(tmp, filepath.Base(pin.URL))
		f, err := os.OpenFile(paths[i], os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", err
		}
		digest := sha256.New()
		err = ironDownload(pin.URL, io.MultiWriter(f, digest))
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return "", errors.New("could not download iron-proxy release files")
		}
		if hex.EncodeToString(digest.Sum(nil)) != pin.SHA256 {
			return "", errors.New("iron-proxy release checksum mismatch")
		}
	}
	checks, err := os.ReadFile(paths[1])
	if err != nil {
		return "", err
	}
	covered := false
	for _, line := range strings.Split(strings.TrimPrefix(string(checks), "\ufeff"), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && strings.TrimLeft(fields[1], "*") == filepath.Base(paths[0]) {
			covered = fields[0] == pins[0].SHA256
			break
		}
	}
	if !covered {
		return "", errors.New("release checksums do not cover the pinned archive")
	}
	if gpg, err := exec.LookPath("gpg"); err == nil {
		dir := filepath.Join(tmp, "gnupg")
		if err = os.Mkdir(dir, 0700); err != nil {
			return "", err
		}
		for _, args := range [][]string{{"--import", paths[3]}, {"--verify", paths[2], paths[1]}} {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			cmd := exec.CommandContext(ctx, gpg, append([]string{"--homedir", dir, "--batch", "--no-tty", "--no-options", "--no-auto-key-retrieve"}, args...)...)
			cmd.Env = []string{"HOME=" + dir, "PATH=" + os.Getenv("PATH")}
			err = cmd.Run()
			cancel()
			if err != nil {
				return "", errors.New("GPG signature verification failed")
			}
		}
	}
	binary := filepath.Join(tmp, "iron-proxy")
	if err := extractIronProxy(paths[0], binary); err != nil {
		return "", err
	}
	if err := os.Rename(binary, dest); err != nil {
		return "", err
	}
	return dest, nil
}

func extractIronProxy(path, dest string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	gzipReader, err := gzip.NewReader(src)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	archive := tar.NewReader(gzipReader)
	found := false
	for {
		item, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if !filepath.IsLocal(item.Name) {
			return errors.New("unsafe iron-proxy archive path")
		}
		if filepath.Base(item.Name) != "iron-proxy" || item.Typeflag == tar.TypeDir {
			continue
		}
		if item.Typeflag != tar.TypeReg || item.Size <= 0 || item.Size > 256<<20 || found {
			return errors.New("invalid iron-proxy executable in release archive")
		}
		f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
		if err != nil {
			return err
		}
		_, err = io.CopyN(f, archive, item.Size)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		found = true
	}
	if !found {
		return errors.New("verified archive contains no iron-proxy executable")
	}
	return nil
}
