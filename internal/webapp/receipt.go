package webapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
)

// Source digest from scripts/build/freshness.mjs over webappInputs at
// Revision. A CLI build never needs to run Node or a package installer just
// to check an existing renderer, including a read-only installation.
const sourceHash = "d7ec9761cfa0fab8ced3f260faec158badddc3ea6b83229d2bd172f6c9e49a94"

func Current(dist string) bool {
	if Missing(dist) != "" {
		return false
	}
	root, err := os.OpenRoot(dist)
	if err != nil {
		return false
	}
	defer root.Close()
	rev, err := root.ReadFile(".hermes-go-revision")
	if err != nil || strings.TrimSpace(string(rev)) != Revision {
		return false
	}
	b, err := root.ReadFile("hermes-build.json")
	var receipt struct {
		Schema              int
		Product, OutputHash string
		Inputs              struct{ SourceHash string }
	}
	if err != nil || json.Unmarshal(b, &receipt) != nil || receipt.Schema != 1 || receipt.Product != "webapp" || receipt.Inputs.SourceHash != sourceHash {
		return false
	}
	hash, err := outputHash(root.FS())
	return err == nil && receipt.OutputHash == hash
}

func outputHash(files fs.FS) (string, error) {
	hash := sha256.New()
	err := fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch name {
		case ".", "hermes-build.json", ".hermes-product", ".hermes-go-revision", "LICENSE.upstream":
			return nil
		}
		base := path.Base(name)
		if base == ".DS_Store" || base == ".localized" || base == "Thumbs.db" || base == "Desktop.ini" || strings.HasPrefix(base, "._") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		io.WriteString(hash, name+"\x00")
		if d.IsDir() {
			io.WriteString(hash, "directory\x00")
			return nil
		}
		if !d.Type().IsRegular() {
			return errors.New("invalid Webapp build entry")
		}
		f, err := files.Open(name)
		if err != nil {
			return err
		}
		_, err = io.Copy(hash, f)
		_ = f.Close()
		io.WriteString(hash, "\x00")
		return err
	})
	return hex.EncodeToString(hash.Sum(nil)), err
}
