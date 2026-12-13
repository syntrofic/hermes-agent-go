// Package vault maintains the encrypted local browser vault. Only metadata
// leaves the store. All mutations hold the upstream interprocess lock.
package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/fernet/fernet-go"
)

type Store struct {
	base  string
	chain keychain
}

var localMu sync.Mutex
var invalidCiphertext = errors.New("vault file could not be decrypted (key mismatch or corruption)")
var missingKey = errors.New("The vault key could not be found. The encrypted vault was left untouched. Restore its original key before trying again.")

func GetStore() *Store             { return &Store{base: Dir(), chain: systemChain{}} }
func (s *Store) vaultPath() string { return filepath.Join(s.base, "vault.json.enc") }

func (s *Store) locked(fn func() error) error {
	localMu.Lock()
	defer localMu.Unlock()
	if err := os.MkdirAll(s.base, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(s.base)
	if err != nil || !info.IsDir() {
		return errors.New("invalid vault directory")
	}
	if info.Mode().Perm()&0077 != 0 {
		if err = os.Chmod(s.base, 0700); err != nil {
			return err
		}
	}
	lock, err := os.OpenFile(filepath.Join(s.base, ".vault.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if st, e := lock.Stat(); e != nil || !st.Mode().IsRegular() {
		return errors.New("invalid vault lock")
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

func vaultRead(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("invalid vault file")
	}
	return io.ReadAll(f)
}

func vaultWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".vault-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (s *Store) readAll() ([]map[string]any, error) {
	blob, err := vaultRead(s.vaultPath())
	if err != nil || len(blob) == 0 {
		return nil, err
	}
	key, err := s.key(false)
	if err != nil {
		return nil, err
	}
	plain := fernet.VerifyAndDecrypt(bytes.TrimSpace(blob), 0, []*fernet.Key{key})
	if plain == nil {
		return nil, invalidCiphertext
	}
	defer clear(plain)
	var data struct {
		Items []map[string]any `json:"items"`
	}
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.UseNumber()
	if err := dec.Decode(&data); err != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("vault file is corrupted (invalid JSON)")
	}
	return data.Items, nil
}

func (s *Store) writeAll(items []map[string]any) error {
	key, err := s.key(true)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(map[string]any{"version": 1, "items": items})
	if err != nil {
		return errors.New("invalid vault item")
	}
	defer clear(plain)
	blob, err := fernet.EncryptAndSign(plain, key)
	if err != nil {
		return errors.New("could not encrypt vault")
	}
	return vaultWrite(s.vaultPath(), blob)
}

func (s *Store) ListItems() ([]map[string]any, error) {
	out := []map[string]any{}
	err := s.locked(func() error {
		items, err := s.readAll()
		if err != nil {
			return err
		}
		for _, rec := range items {
			out = append(out, metaDict(rec))
		}
		return nil
	})
	return out, err
}

// ListItemsForTest is a metadata-only test helper with the same store read path.
func (s *Store) ListItemsForTest() []map[string]any {
	items, _ := s.ListItems()
	return items
}

func (s *Store) RemoveItem(id string) (bool, error) {
	found := false
	err := s.locked(func() error {
		items, err := s.readAll()
		if err != nil {
			return err
		}
		next := make([]map[string]any, 0, len(items))
		for _, rec := range items {
			if str(rec["id"]) == id {
				found = true
				continue
			}
			next = append(next, rec)
		}
		if !found {
			return nil
		}
		return s.writeAll(next)
	})
	return found && err == nil, err
}
