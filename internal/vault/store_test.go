package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sync"
	"testing"
)

type testChain struct {
	data map[string]string
	bad  bool
}

func (s *testChain) save(account, value string) error { s.data[account] = value; return nil }
func (s *testChain) load(account string) (string, error) {
	if s.bad {
		return "", unavailable
	}
	v, ok := s.data[account]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}
func (s *testChain) remove(account string) error { delete(s.data, account); return nil }

func testVault(t *testing.T) *Store {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HERMES_HOME", root)
	t.Setenv("HOME", root)
	s := GetStore()
	s.chain = &testChain{data: map[string]string{}}
	return s
}
func fileData(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func TestVaultPythonFixture(t *testing.T) {
	s := testVault(t)
	var data struct {
		Key, Encrypted string
		Metadata       map[string]any
	}
	if err := json.Unmarshal(fileData(t, "../../testdata/vault/fixture.json"), &data); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(s.base, 0700); err != nil {
		t.Fatal(err)
	}
	for path, v := range map[string]string{s.vaultPath(): data.Encrypted, s.keyPath(): data.Key} {
		if err := os.WriteFile(path, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	items, err := s.ListItems()
	if err != nil || len(items) != 1 || !reflect.DeepEqual(items[0], data.Metadata) {
		t.Fatalf("metadata mismatch: %v", err)
	}
	if ok, err := s.RemoveItem("wrong"); err != nil || ok {
		t.Fatal(ok, err)
	}
	if string(fileData(t, s.vaultPath())) != data.Encrypted {
		t.Fatal("read changed original")
	}
	if ok, err := s.RemoveItem(str(data.Metadata["id"])); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if items, err = s.ListItems(); err != nil || len(items) > 0 {
		t.Fatal(err)
	}
}
func fakeLogin() map[string]any {
	return map[string]any{"identifier": "tester", "identifier_type": "username", "password": "dummy-secret", "otp_secret": "otpauth://totp/example?secret=ABCD2345&digits=8"}
}

func TestVaultMigrationVerified(t *testing.T) {
	s := testVault(t)
	meta, err := s.AddItem("login", "sample", "HTTPS://Example.invalid:443/path", fakeLogin())
	if err != nil || meta["origin"] != "https://example.invalid" || meta["has_otp"] != true {
		t.Fatal(err)
	}
	data := fileData(t, s.vaultPath())
	if bytes.Contains(data, []byte("dummy-secret")) || meta["secret"] != nil || meta["password"] != nil {
		t.Fatal("secret exposed")
	}
	for _, path := range []string{s.vaultPath(), s.keyPath()} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
			t.Fatal(err)
		}
	}
	chain := s.chain.(*testChain)
	key := fileData(t, s.keyPath())
	chain.bad = true
	if err = s.MigrateKey("keychain"); err == nil || !bytes.Equal(fileData(t, s.keyPath()), key) {
		t.Fatal("unverified move")
	}
	chain.bad = false
	if err = s.MigrateKey("keychain"); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.keyPath()); !os.IsNotExist(err) {
		t.Fatal("retained file key")
	}
	if items, err := s.ListItems(); err != nil || len(items) != 1 {
		t.Fatal(err)
	}
	if err = s.MigrateKey("file"); err != nil || len(chain.data) > 0 || !bytes.Equal(fileData(t, s.keyPath()), key) {
		t.Fatal("roundtrip", err)
	}
	if !bytes.Equal(fileData(t, s.vaultPath()), data) {
		t.Fatal("unnecessary re-encryption")
	}
	if err = os.Remove(s.keyPath()); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AddItem("login", "other", "https://example.invalid", fakeLogin()); !errors.Is(err, missingKey) {
		t.Fatal(err)
	}
	if !bytes.Equal(fileData(t, s.vaultPath()), data) {
		t.Fatal("replaced encrypted vault")
	}
	if err = os.WriteFile(s.keyPath(), key, 0600); err != nil {
		t.Fatal(err)
	}
	data[len(data)/2] ^= 1
	if err = os.WriteFile(s.vaultPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ListItems(); !errors.Is(err, invalidCiphertext) {
		t.Fatal(err)
	}
	if err = s.MigrateKey("keychain"); !errors.Is(err, invalidCiphertext) {
		t.Fatal(err)
	}
	if !bytes.Equal(fileData(t, s.keyPath()), key) || !bytes.Equal(fileData(t, s.vaultPath()), data) {
		t.Fatal("corruption overwritten")
	}
}
func TestVaultConcurrentEdits(t *testing.T) {
	s := testVault(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, err := GetStore().AddItem("login", fmt.Sprint(i), "http://[::1]:80/a", fakeLogin()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	items, err := s.ListItems()
	if err != nil || len(items) != 8 {
		t.Fatal(len(items), err)
	}
}
