package cli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/egress"
)

const testBWProject = "11111111-2222-4333-8444-555555555555"

func TestSecretSourcesMatchOfficial(t *testing.T) {
	t.Setenv("HERMES_RUNTIME_DIR", t.TempDir())
	replayOracleHomeSuite(t, "secret_sources.json")
}

func secretTestHome(t *testing.T) string {
	t.Helper()
	dir := gatewayHome(t)
	for _, key := range []string{"BWS_SERVER_URL", opTokenEnv, bwsTokenEnv, "TESTONLY_SESSION", "TESTONLY_API_KEY", "TESTONLY_KEEP", "TESTONLY_MISSING"} {
		t.Setenv(key, "")
	}
	t.Setenv("HERMES_RUNTIME_DIR", filepath.Join(dir, "runtime"))
	t.Setenv("TESTONLY_UNRELATED", "unrelated-secret")
	t.Setenv("OP_CONNECT_TOKEN", "testonly-connect-token")
	t.Setenv("OP_CONNECT_HOST", "https://connect.invalid")
	t.Setenv("PATH", dir)
	for _, name := range []string{"op", "bws"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 88\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	command, download, pin := secretCommand, secretDownload, bwsPinJSON
	t.Cleanup(func() { secretCommand, secretDownload, bwsPinJSON = command, download, pin })
	secretCommand = func(_ string, _, _ []string) (string, error) {
		t.Fatal("unexpected secret CLI subprocess")
		return "", nil
	}
	secretDownload = func(string, io.Writer) error { t.Fatal("unexpected network request"); return nil }
	return dir
}

func checkSecretCLI(t *testing.T, code int, want string, args ...string) {
	t.Helper()
	rc, out, e := run(append([]string{"secrets"}, args...)...)
	for _, hidden := range []string{"TESTONLY_value", "TESTONLY_rejected", "TESTONLY_token", "TESTONLY_rotated", "TESTONLY_untrusted", "testonly-connect-token"} {
		if strings.Contains(out+e, hidden) {
			t.Fatal("secret value leaked to the console")
		}
	}
	if rc != code || !strings.Contains(out+e, want) {
		t.Fatalf("expected rc %d and %q, got rc %d %q", code, want, rc, out+e)
	}
}

func TestSecretsBareGroupHelp(t *testing.T) {
	secretTestHome(t)
	for _, group := range []string{"bitwarden", "bw", "onepassword", "1password", "op"} {
		checkSecretCLI(t, 1, "usage: hermes secrets", group)
	}
	checkSecretCLI(t, 1, "is not an op://", "op", "set", "TESTONLY_API_KEY", "TESTONLY_untrusted")
	checkSecretCLI(t, 1, "Invalid Bitwarden server URL", "bw", "setup", "--access-token", "0.TESTONLY_token", "--server-url", "https://user:TESTONLY_untrusted@vault.invalid", "--project-id", testBWProject)
	checkSecretCLI(t, 1, "project_id must be", "bw", "setup", "--access-token", "0.TESTONLY_token", "--server-url", "https://vault.invalid", "--project-id=--invalid=project")
}

func secretFakeEnv(t *testing.T, env, args []string, key string) string {
	t.Helper()
	if strings.Contains(strings.Join(args, " "), "TESTONLY_token") {
		t.Fatal("sent token through argv")
	}
	var token string
	for _, pair := range env {
		name, v, _ := strings.Cut(pair, "=")
		if name == key {
			token = v
		}
		if name == "TESTONLY_UNRELATED" || name == "OP_CONNECT_HOST" || name == "OP_CONNECT_TOKEN" || strings.HasPrefix(name, "OP_SESSION_") {
			t.Fatal("unexpected child environment")
		}
	}
	if args[0] == "--version" && token != "" {
		t.Fatal("exposed token to version probe")
	}
	return token
}

func TestSecretsOnePasswordOffline(t *testing.T) {
	dir := secretTestHome(t)
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("secrets:\n  preserve_existing: [TESTONLY_KEEP]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TESTONLY_KEEP", "preserved")
	calls := 0
	secretCommand = func(path string, env, args []string) (string, error) {
		if path != filepath.Join(dir, "op") {
			t.Fatal("unexpected CLI resolved")
		}
		token := secretFakeEnv(t, env, args, opTokenEnv)
		switch args[0] {
		case "--version":
			return "2.30.0", nil
		case "whoami":
			if !slices.Equal(args, []string{"whoami", "--account", "local"}) {
				t.Fatal("wrong whoami account")
			}
			if token == "TESTONLY_rejected" {
				return token, errors.New(token)
			}
			if token != "TESTONLY_token" && token != "TESTONLY_rotated" {
				t.Fatal("wrong candidate")
			}
			return "test-account", nil
		case "read":
			if token != "TESTONLY_token" || len(args) != 5 || args[1] != "--account" || args[2] != "local" || args[3] != "--" {
				t.Fatal("invalid read")
			}
			calls++
			switch args[4] {
			case "op://Vault/Item/api key":
				return " TESTONLY_value \n", nil
			case "op://Vault/Item/missing":
				return "", errors.New("TESTONLY_rejected")
			default:
				t.Fatal("guarded reference should not invoke op")
			}
		}
		t.Fatal("unexpected op action")
		return "", nil
	}
	checkSecretCLI(t, 0, "enabled", "op", "setup", "--account", "local", "--token-env", "TESTONLY_SESSION", "--token", "TESTONLY_token", "--binary-path", filepath.Join(dir, "op"))
	for k, v := range map[string]string{"TESTONLY_SESSION": "token", "TESTONLY_API_KEY": "api key", "TESTONLY_MISSING": "missing", "TESTONLY_KEEP": "keep", "HERMES_HOME": "home", "PATH": "path", bwsTokenEnv: "other token"} {
		checkSecretCLI(t, 0, "mapped", "1password", "set", k, "op://Vault/Item/"+v)
	}
	checkSecretCLI(t, 0, "TESTONLY_API_KEY", "op", "status")
	checkSecretCLI(t, 0, "would export", "op", "sync")
	if calls != 2 || os.Getenv("TESTONLY_API_KEY") != "" {
		t.Fatal("dry-run read or exported the wrong keys")
	}
	checkSecretCLI(t, 0, "Exported 1 secret", "onepassword", "sync", "--apply")
	if calls != 4 || os.Getenv("TESTONLY_API_KEY") != " TESTONLY_value " || os.Getenv("TESTONLY_KEEP") != "preserved" || os.Getenv("PATH") != dir || os.Getenv("HERMES_HOME") != dir || os.Getenv("TESTONLY_SESSION") != "TESTONLY_token" {
		t.Fatal("export policy mismatch")
	}
	checkSecretCLI(t, 1, "nothing was changed", "op", "token", "--token", "TESTONLY_rejected")
	if sendEnv("TESTONLY_SESSION") != "TESTONLY_token" {
		t.Fatal("failed verification overwrote credentials")
	}
	checkSecretCLI(t, 0, "Token accepted", "op", "token", "--token", "TESTONLY_rotated")
	if sendEnv("TESTONLY_SESSION") != "TESTONLY_rotated" {
		t.Fatal("rotation failed")
	}
	checkSecretFiles(t, dir)
}

func checkSecretFiles(t *testing.T, dir string) {
	t.Helper()
	for _, file := range []string{".env", "config.yaml"} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil || bytes.Contains(data, []byte("TESTONLY_value")) || bytes.Contains(data, []byte("TESTONLY_rejected")) {
			t.Fatal("unexpected secret persistence")
		}
		if file == "config.yaml" && bytes.Contains(data, []byte("TESTONLY_rotated")) {
			t.Fatal("token in config.yaml")
		}
		if info, err := os.Stat(filepath.Join(dir, file)); err != nil || info.Mode().Perm()&0077 != 0 {
			t.Fatal("credential file is not private")
		}
	}
}

func TestSecretsBitwardenOffline(t *testing.T) {
	dir := secretTestHome(t)
	t.Setenv("TESTONLY_KEEP", "existing")
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("secrets:\n  bitwarden:\n    override_existing: false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	secretCommand = func(path string, env, args []string) (string, error) {
		if path != filepath.Join(dir, "bws") {
			t.Fatal("unexpected bws binary")
		}
		token := secretFakeEnv(t, env, args, bwsTokenEnv)
		if args[0] == "--version" {
			return "bws 2.0.0", nil
		}
		if !slices.Contains(env, "BWS_SERVER_URL=https://vault.invalid") {
			t.Fatal("wrong server")
		}
		if token == "0.TESTONLY_rejected" {
			return token, errors.New(token)
		}
		if token != "0.TESTONLY_token" && token != "0.TESTONLY_rotated" {
			t.Fatal("unexpected bootstrap token")
		}
		if slices.Equal(args, []string{"project", "list", "--output", "json"}) {
			return fmt.Sprintf(`[{"id":"%s","name":"local"}]`, testBWProject), nil
		}
		if !slices.Equal(args, []string{"secret", "list", "--output", "json", "--", testBWProject}) {
			t.Fatal("unexpected bws invocation")
		}
		return `[{"key":"TESTONLY_API_KEY","value":"TESTONLY_value"},{"key":"TESTONLY_KEEP","value":"wrong"},{"key":"BWS_ACCESS_TOKEN","value":"wrong"},{"key":"HERMES_HOME","value":"wrong"},{"key":"PATH","value":"wrong"},{"key":"bad-name","value":"wrong"}]`, nil
	}
	checkSecretCLI(t, 0, "is enabled", "bw", "setup", "--access-token", "0.TESTONLY_token", "--server-url", "https://vault.invalid", "--project-id", testBWProject)
	checkSecretCLI(t, 0, "passed", "bitwarden", "status")
	checkSecretCLI(t, 0, "would export", "bw", "sync")
	if sendEnv("TESTONLY_API_KEY") != "" {
		t.Fatal("dry-run changed env")
	}
	checkSecretCLI(t, 0, "Exported 1 secret", "bw", "sync", "--apply")
	if os.Getenv("TESTONLY_API_KEY") != "TESTONLY_value" || os.Getenv("TESTONLY_KEEP") != "existing" || os.Getenv("PATH") != dir || os.Getenv("HERMES_HOME") != dir || os.Getenv(bwsTokenEnv) != "0.TESTONLY_token" {
		t.Fatal("unexpected export")
	}
	checkSecretCLI(t, 1, "nothing was changed", "bw", "token", "--access-token", "0.TESTONLY_rejected")
	if sendEnv(bwsTokenEnv) != "0.TESTONLY_token" {
		t.Fatal("failed verification altered active token")
	}
	checkSecretCLI(t, 0, "Token accepted", "bw", "token", "--access-token", "0.TESTONLY_rotated")
	if sendEnv(bwsTokenEnv) != "0.TESTONLY_rotated" {
		t.Fatal("rotation failed")
	}
	values, _, err := egress.FetchBitwardenSecrets("0.TESTONLY_rotated", testBWProject)
	if err != nil || values["TESTONLY_API_KEY"] != "TESTONLY_value" {
		t.Fatal("proxy hook failed")
	}
	checkSecretFiles(t, dir)
}

func TestSecretsBWSInstallOffline(t *testing.T) {
	secretTestHome(t)
	path, artifact := bwsArtifact()
	if artifact.SHA256 == "" {
		t.Skip("no bws pin for this build")
	}
	var raw bytes.Buffer
	z := zip.NewWriter(&raw)
	w, err := z.Create("bws")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("#!/bin/sh\necho 'bws 2.0.0'\n")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	secretDownload = func(url string, w io.Writer) error {
		if url != artifact.URL {
			t.Fatal("used unpinned URL")
		}
		_, err := w.Write(raw.Bytes())
		return err
	}
	checkSecretCLI(t, 1, "checksum mismatch", "bw", "install")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("invalid archive installed")
	}
	digest := sha256.Sum256(raw.Bytes())
	bwsPinJSON = bytes.ReplaceAll(bwsPinJSON, []byte(artifact.SHA256), []byte(hex.EncodeToString(digest[:])))
	secretCommand = runSecretCommand
	checkSecretCLI(t, 0, "bws 2.0.0", "bw", "install", "--force")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("invalid installation")
	}
}
