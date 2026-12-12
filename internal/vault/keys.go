package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/fernet/fernet-go"
	"github.com/google/uuid"
)

const keyService = "Hermes Agent vault key"

var accountID = regexp.MustCompile(`^vault-[a-f0-9]{32}$`)
var unavailable = errors.New("the OS keychain is not available")

type keychain interface {
	load(string) (string, error)
	save(string, string) error
	remove(string) error
}
type systemChain struct{}

func chainTool() string {
	switch runtime.GOOS {
	case "darwin":
		return "/usr/bin/security"
	case "linux":
		return "/usr/bin/secret-tool"
	}
	return ""
}
func KeychainLabel() string {
	if _, err := os.Stat(chainTool()); err != nil {
		return "unavailable"
	}
	if runtime.GOOS == "darwin" {
		return "macOS Keychain"
	}
	return "Secret Service"
}

// Only operate on the Hermes service and generated account names. The key
// travels over a pipe, never in argv, the environment or an error message.
func keyCall(op, account, value string) (string, error) {
	if !accountID.MatchString(account) || chainTool() == "" {
		return "", unavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	var args []string
	input := ""
	if runtime.GOOS == "darwin" {
		switch op {
		case "get":
			args = []string{"find-generic-password", "-s", keyService, "-a", account, "-w"}
		case "save":
			key, err := fernet.DecodeKey(value)
			if err != nil || key.Encode() != value {
				return "", unavailable
			}
			args = []string{"-i"}
			input = fmt.Sprintf("add-generic-password -s '%s' -a %s -w %s\n", keyService, account, value)
		case "delete":
			args = []string{"delete-generic-password", "-s", keyService, "-a", account}
		}
	} else {
		switch op {
		case "get":
			args = []string{"lookup"}
		case "save":
			args = []string{"store", "--label=" + keyService}
			input = value
		case "delete":
			args = []string{"clear"}
		}
		args = append(args, "service", keyService, "username", account)
	}
	cmd := exec.CommandContext(ctx, chainTool(), args...)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		return "", unavailable
	}
	return strings.TrimSpace(string(out)), nil
}

func (systemChain) load(account string) (string, error) { return keyCall("get", account, "") }
func (systemChain) save(account, value string) error {
	_, err := keyCall("save", account, value)
	return err
}
func (systemChain) remove(account string) error { _, err := keyCall("delete", account, ""); return err }

type KeyLocation struct {
	Storage   string `json:"storage"`
	Service   string `json:"service,omitempty"`
	Account   string `json:"account,omitempty"`
	Directory string `json:"vault_dir,omitempty"`
	Path      string `json:"-"`
}

func KeyStorage() string {
	cfg := vaultCfgSection()
	if value := strings.ToLower(strings.TrimSpace(str(cfg["key_storage"]))); value != "" {
		return value
	}
	return "file"
}
func (s *Store) refPath() string { return filepath.Join(s.base, "vault.keyref") }
func (s *Store) keyPath() string { return filepath.Join(s.base, "vault.key") }
func (s *Store) location() (KeyLocation, error) {
	loc := KeyLocation{Storage: "none", Path: s.keyPath()}
	b, err := vaultRead(s.refPath())
	if err != nil {
		return loc, err
	}
	if b != nil {
		if json.Unmarshal(b, &loc) != nil || loc.Storage != "keychain" || loc.Service != keyService || !accountID.MatchString(loc.Account) {
			return loc, errors.New("invalid vault key reference")
		}
	}
	if st, err := os.Lstat(s.keyPath()); err == nil {
		if !st.Mode().IsRegular() {
			return loc, errors.New("invalid vault key file")
		}
		loc.Storage = "file"
	} else if !os.IsNotExist(err) {
		return loc, err
	}
	return loc, nil
}
func (s *Store) Location() (loc KeyLocation, err error) {
	err = s.locked(func() error { var e error; loc, e = s.location(); return e })
	return
}
func (s *Store) saveReference(key *fernet.Key) error {
	dir, err := filepath.EvalSymlinks(s.base)
	if err != nil {
		return err
	}
	account := "vault-" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ref := KeyLocation{Storage: "keychain", Service: keyService, Directory: dir, Account: account}
	if err = s.chain.save(account, key.Encode()); err != nil {
		return unavailable
	}
	value, err := s.chain.load(account)
	if err != nil || value != key.Encode() {
		_ = s.chain.remove(account)
		return errors.New("could not verify the vault key in the OS keychain")
	}
	data, _ := json.Marshal(ref)
	if err = vaultWrite(s.refPath(), data); err != nil {
		return err
	}
	return nil
}
func (s *Store) key(create bool) (*fernet.Key, error) {
	loc, err := s.location()
	if err != nil {
		return nil, err
	}
	var value string
	switch loc.Storage {
	case "file":
		raw, e := vaultRead(s.keyPath())
		if e != nil {
			return nil, e
		}
		value = strings.TrimSpace(string(raw))
	case "keychain":
		value, err = s.chain.load(loc.Account)
		if err != nil {
			return nil, unavailable
		}
	default:
		if !create {
			return nil, missingKey
		}
		cipher, err := vaultRead(s.vaultPath())
		if err != nil {
			return nil, err
		}
		if len(cipher) > 0 {
			return nil, missingKey
		}
		var k fernet.Key
		if err = k.Generate(); err != nil {
			return nil, err
		}
		if KeyStorage() == "keychain" {
			err = s.saveReference(&k)
		} else {
			err = vaultWrite(s.keyPath(), []byte(k.Encode()))
		}
		if err != nil {
			return nil, err
		}
		return &k, nil
	}
	key, err := fernet.DecodeKey(value)
	if err != nil || key.Encode() != value {
		return nil, missingKey
	}
	return key, nil
}

// MigrateKey verifies the current ciphertext and destination before releasing
// the old copy. A copied profile never deletes its source keychain entry.
func (s *Store) MigrateKey(target string) error {
	if target != "file" && target != "keychain" {
		return errors.New("invalid vault key storage")
	}
	return s.locked(func() error {
		loc, err := s.location()
		if err != nil {
			return err
		}
		blob, err := vaultRead(s.vaultPath())
		if err != nil {
			return err
		}
		if loc.Storage == "none" {
			if len(blob) > 0 {
				return missingKey
			}
			if _, system := s.chain.(systemChain); system && target == "keychain" && KeychainLabel() == "unavailable" {
				return unavailable
			}
			return nil
		}
		key, err := s.key(false)
		if err != nil {
			return err
		}
		if len(blob) > 0 {
			data := fernet.VerifyAndDecrypt(bytes.TrimSpace(blob), 0, []*fernet.Key{key})
			if data == nil {
				return invalidCiphertext
			}
			clear(data)
		}
		dir, err := filepath.EvalSymlinks(s.base)
		if err != nil {
			return err
		}
		if target == "keychain" {
			if loc.Storage == target && loc.Directory == dir {
				return nil
			}
			if err = s.saveReference(key); err != nil {
				return err
			}
			if loc.Storage == "file" {
				return os.Remove(s.keyPath())
			}
			return nil
		}
		if loc.Storage != "file" {
			if err = vaultWrite(s.keyPath(), []byte(key.Encode())); err != nil {
				return err
			}
			if verify, e := s.key(false); e != nil || verify == nil || *verify != *key {
				return errors.New("could not verify vault.key")
			}
		}
		if loc.Account != "" {
			if loc.Directory == dir {
				previous, e := s.chain.load(loc.Account)
				if e != nil || previous != key.Encode() || s.chain.remove(loc.Account) != nil {
					return nil
				}
			}
			return os.Remove(s.refPath())
		}
		return nil
	})
}
