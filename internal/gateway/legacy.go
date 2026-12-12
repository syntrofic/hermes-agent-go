package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Legacy installations wrote hermes.service only. Check an actual ExecStart
// directive in that unit, never a comment, symlink or a profile-specific unit.
func (s *Supervisor) LegacyPath() string { return filepath.Join(s.UnitDir, "hermes.service") }

func (s *Supervisor) legacyUnit() os.FileInfo {
	if s.Platform != "linux" || s.validate() != nil {
		return nil
	}
	st, err := os.Lstat(s.LegacyPath())
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1<<20 {
		return nil
	}
	body, err := os.ReadFile(s.LegacyPath())
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(body), "\n") {
		raw, found := strings.CutPrefix(strings.TrimSpace(line), "ExecStart=")
		if !found {
			continue
		}
		for _, token := range []string{"hermes_cli.main gateway", "hermes_cli/main.py gateway", "gateway/run.py", " hermes gateway ", "/hermes gateway "} {
			if strings.Contains(" "+raw+" ", token) {
				return st
			}
		}
	}
	return nil
}

func (s *Supervisor) HasLegacyUnit() bool { return s.legacyUnit() != nil }

func (s *Supervisor) RemoveLegacyUnit() error {
	before := s.legacyUnit()
	if before == nil {
		return errors.New("legacy unit ownership could not be established")
	}
	if s.System && s.UID != 0 {
		return errors.New("system-scope legacy units require root to remove")
	}
	for _, action := range []string{"stop", "disable"} {
		after := s.legacyUnit()
		if after == nil || !os.SameFile(before, after) {
			return errors.New("legacy unit changed")
		}
		if _, err := s.invoke(90*time.Second, "systemctl", action, "hermes.service"); err != nil {
			return err
		}
	}
	after := s.legacyUnit()
	if after == nil || !os.SameFile(before, after) {
		return errors.New("legacy unit changed")
	}
	if err := os.Remove(s.LegacyPath()); err != nil {
		return err
	}
	_, err := s.invoke(30*time.Second, "systemctl", "daemon-reload")
	return err
}
