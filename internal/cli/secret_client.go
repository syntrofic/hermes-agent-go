package cli

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
)

//go:embed secret_bws_pin.json
var bwsPinJSON []byte

var (
	secretCommand   = runSecretCommand
	secretDownload  = downloadCUA
	secretProjectID = regexp.MustCompile(`(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

type secretClient struct {
	binary                 string
	onepassword            bool
	server, account, token string
}

func runSecretCommand(path string, env, args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	// The source CLI may include actual secrets in diagnostics, including
	// rejected tokens. No child output is forwarded to the console on failure.
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return "", errors.New("could not prepare secret-source CLI")
	}
	if err := cmd.Start(); err != nil {
		return "", errors.New("could not start secret-source CLI")
	}
	const limit = 8 << 20
	out, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	if err != nil || len(out) > limit {
		cancel()
		_ = cmd.Wait()
		return "", errors.New("invalid secret-source response")
	}
	if cmd.Wait() != nil {
		return "", errors.New("secret-source CLI request failed")
	}
	return string(out), nil
}

func (client secretClient) call(args ...string) (string, error) {
	if client.binary == "" {
		return "", errors.New("secret-source CLI not installed")
	}
	keys := []string{"HOME", "USER", "PATH", "LANG", "TMPDIR", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "SSL_CERT_FILE", "SSL_CERT_DIR"}
	var env []string
	checkVersion := len(args) > 0 && args[0] == "--version"
	if !checkVersion {
		if client.onepassword {
			if client.token != "" {
				env = append(env, "OP_SERVICE_ACCOUNT_TOKEN="+client.token)
			} else {
				keys = append(keys, "OP_ACCOUNT", "OP_CONFIG_DIR", "OP_CONNECT_HOST", "OP_CONNECT_TOKEN", "OP_LOAD_DESKTOP_APP_SETTINGS")
				for _, item := range os.Environ() {
					if key, _, ok := strings.Cut(item, "="); ok && strings.HasPrefix(key, "OP_SESSION_") && dotenv.NameRE.MatchString(key) {
						env = append(env, item)
					}
				}
			}
		} else {
			if client.server != "" {
				if !validSecretServer(client.server) {
					return "", errors.New("invalid Bitwarden server URL")
				}
				env = append(env, "BWS_SERVER_URL="+client.server)
			}
			if client.token == "" {
				return "", errors.New("missing Bitwarden access token")
			}
			env = append(env, "BWS_ACCESS_TOKEN="+client.token)
		}
	}
	for _, key := range keys {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return secretCommand(client.binary, env, args)
}

func (client secretClient) version() string {
	raw, err := client.call("--version")
	if err != nil {
		return "version unknown"
	}
	raw, _, _ = strings.Cut(strings.TrimSpace(raw), "\n")
	if client.token != "" {
		raw = strings.ReplaceAll(raw, client.token, "<hidden>")
	}
	if len(raw) > 120 {
		return "version unknown"
	}
	return peerDisplay(raw)
}

func (client secretClient) opArgs(verb string) []string {
	args := []string{verb}
	if client.account != "" {
		args = append(args, "--account", client.account)
	}
	return args
}

func (client secretClient) identity() (string, error) {
	raw, err := client.call(client.opArgs("whoami")...)
	if err != nil || strings.TrimSpace(raw) == "" {
		return "", errors.New("could not verify the 1Password session")
	}
	identity, _, _ := strings.Cut(strings.TrimSpace(raw), "\n")
	if client.token != "" {
		identity = strings.ReplaceAll(identity, client.token, "<hidden>")
	}
	if len(identity) > 160 {
		return "", errors.New("invalid 1Password identity")
	}
	return peerDisplay(identity), nil
}

func (client secretClient) readReference(reference string) (string, error) {
	if !validOPReference(reference) {
		return "", errors.New("invalid op reference")
	}
	args := append(client.opArgs("read"), "--", reference)
	raw, err := client.call(args...)
	if err != nil || strings.TrimSpace(raw) == "" || strings.ContainsRune(raw, 0) {
		return "", errors.New("could not resolve 1Password reference")
	}
	return strings.TrimRight(raw, "\r\n"), nil
}

type bwsProject struct{ ID, Name string }

func (client secretClient) projects() ([]bwsProject, error) {
	raw, err := client.call("project", "list", "--output", "json")
	var projects []bwsProject
	if err != nil || json.Unmarshal([]byte(raw), &projects) != nil || projects == nil {
		return nil, errors.New("could not verify the Bitwarden account")
	}
	return projects, nil
}

func (client secretClient) projectValues(id string) (map[string]string, []string, error) {
	if !secretProjectID.MatchString(id) {
		return nil, nil, errors.New("project_id must be a Bitwarden project UUID")
	}
	raw, err := client.call("secret", "list", "--output", "json", "--", id)
	if err != nil {
		return nil, nil, err
	}
	var rows []struct {
		Key   string
		Value *string
	}
	if json.Unmarshal([]byte(raw), &rows) != nil || rows == nil {
		return nil, nil, errors.New("invalid Bitwarden project response")
	}
	values := map[string]string{}
	var warnings []string
	for _, item := range rows {
		if !dotenv.NameRE.MatchString(item.Key) || item.Value == nil || strings.ContainsRune(*item.Value, 0) {
			warnings = append(warnings, "Skipping an invalid secret name or value.")
			continue
		}
		if _, duplicate := values[item.Key]; duplicate {
			warnings = append(warnings, "Duplicate project key: "+item.Key)
			continue
		}
		values[item.Key] = *item.Value
	}
	return values, warnings, nil
}

func bwsArtifact() (string, cuaArtifact) {
	var pin cuaPin
	_ = json.Unmarshal(bwsPinJSON, &pin)
	target := runtime.GOOS + "-" + strings.ReplaceAll(runtime.GOARCH, "amd64", "x64")
	if muslBuild() {
		target += "-musl"
	}
	return filepath.Join(packageStoreRoot(), "bws-"+pin.Version, "bws"), pin.Artifacts[target]
}

func resolveSecretBinary(op bool, pin string) string {
	name := "bws"
	if op {
		name = "op"
		if pin != "" {
			if !filepath.IsAbs(pin) {
				return ""
			}
			name = pin
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if !op {
		path, _ := bwsArtifact()
		if path, err := exec.LookPath(path); err == nil {
			return path
		}
	}
	return ""
}

func installBWS() (string, error) {
	dest, artifact := bwsArtifact()
	if artifact.URL == "" {
		return "", errors.New("no pinned bws build for this platform")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
		return "", err
	}
	raw, err := os.CreateTemp(filepath.Dir(dest), ".archive-*")
	if err != nil {
		return "", err
	}
	defer raw.Close()
	defer os.Remove(raw.Name())
	hash := sha256.New()
	if err := secretDownload(artifact.URL, io.MultiWriter(hash, raw)); err != nil {
		return "", errors.New("could not download bws")
	}
	if hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 {
		return "", errors.New("bws archive checksum mismatch")
	}
	size, err := raw.Seek(0, io.SeekEnd)
	if err != nil {
		return "", err
	}
	archive, err := zip.NewReader(raw, size)
	if err != nil {
		return "", errors.New("invalid bws archive")
	}
	for _, item := range archive.File {
		if filepath.Base(item.Name) != "bws" || !filepath.IsLocal(item.Name) || !item.Mode().IsRegular() || item.UncompressedSize64 > 256<<20 {
			continue
		}
		reader, err := item.Open()
		if err != nil {
			return "", err
		}
		defer reader.Close()
		out, err := os.CreateTemp(filepath.Dir(dest), ".bws-*")
		if err != nil {
			return "", err
		}
		defer os.Remove(out.Name())
		_, err = io.Copy(out, reader)
		if err == nil {
			err = out.Chmod(0700)
		}
		closeErr := out.Close()
		if err != nil || closeErr != nil {
			return "", errors.New("could not write bws")
		}
		if err := os.Rename(out.Name(), dest); err != nil {
			return "", err
		}
		return dest, nil
	}
	return "", fmt.Errorf("bws executable missing from the verified archive")
}
