package home

import (
	_ "embed"
	"os"
	"path/filepath"
)

//go:embed default_soul.md
var defaultSoulMD string

// Subdirs is official hermes_cli.config._HERMES_HOME_SUBDIRS (v0.23.6).
var Subdirs = []string{"cron", "sessions", "logs", "logs/curator", "memories", "pairing", "hooks", "image_cache", "audio_cache", "skills"}

// EnsureSkeleton is official ensure_hermes_home for an unmanaged home: the home and its
// subdirectories (owner-only 0700) and a seeded SOUL.md when none exists.
// Upgrading a legacy template SOUL.md in place is not ported (an existing file is kept).
func EnsureSkeleton() error { return EnsureSkeletonAt(Dir()) }

// EnsureSkeletonAt is ensure_hermes_home for an explicit home directory.
func EnsureSkeletonAt(h string) error {
	for _, d := range append([]string{""}, Subdirs...) {
		p := filepath.Join(h, d)
		if err := os.MkdirAll(p, 0o700); err != nil {
			return err
		}
		os.Chmod(p, 0o700)
	}
	soul := filepath.Join(h, "SOUL.md")
	if _, err := os.Lstat(soul); os.IsNotExist(err) {
		if err := os.WriteFile(soul, []byte(defaultSoulMD), 0o644); err != nil {
			return err
		}
		SecureFile(soul)
	}
	return nil
}

// DefaultSoulMD is official DEFAULT_SOUL_MD.
func DefaultSoulMD() string { return defaultSoulMD }
