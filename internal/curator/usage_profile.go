package curator

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// ProfileUsage is a read-only view of one profile's curation sidecar.
type ProfileUsage struct{ records *pyval.Map }

func UsageAt(dir string) (ProfileUsage, error) {
	path := filepath.Join(dir, "skills", ".usage.json")
	if info, e := os.Lstat(path); e == nil && !info.Mode().IsRegular() {
		return ProfileUsage{}, fmt.Errorf("invalid usage sidecar")
	}
	data, err := readUsageFile(path)
	return ProfileUsage{data}, err
}
func (u ProfileUsage) Locked(name string) bool {
	if u.records == nil {
		return false
	}
	return truthy(mget(getMap(mget(u.records, name)), "locked"))
}
func (u ProfileUsage) Activity(name string) int64 {
	if u.records == nil {
		return 0
	}
	return activityCount(getMap(mget(u.records, name)))
}
func SetLockedAt(dir, name string, locked bool) bool {
	path := filepath.Join(dir, "skills", ".usage.json")
	if name == "" {
		return false
	}
	if info, e := os.Lstat(filepath.Dir(path)); e == nil && !info.IsDir() {
		return false
	}
	if info, e := os.Lstat(path + ".lock"); e == nil && !info.Mode().IsRegular() {
		return false
	}
	unlock, e := fileLock(path + ".lock")
	if e != nil {
		return false
	}
	defer unlock()
	usage, e := UsageAt(dir)
	if e != nil {
		return false
	}
	rec, ok := usage.records.M[name].(*pyval.Map)
	if !ok {
		rec = emptyRecord()
		usage.records.Set(name, rec)
	}
	rec.Set("locked", locked)
	return atomicWriteText(path, dumpJSON(usage.records, 2, true, false), ".usage_") == nil
}
