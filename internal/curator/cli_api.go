package curator

import (
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Exported helpers used by internal/cli's `hermes curator` handlers.

func DumpJSON(v any, indent int, sortKeys, ascii bool) string {
	return dumpJSON(v, indent, sortKeys, ascii)
}
func FmtTS(v any) string               { return fmtTS(v) }
func Truthy(v any) bool                { return truthy(v) }
func Splitlines(s string) []string     { return splitlines(s) }
func ParseISO(v any) (time.Time, bool) { return parseISO(v) }
func PyFixed1(x float64) string        { return pyFixed1(x) }

// EntryTouchedCount is len({i.get("path") for i in before + after}).
func EntryTouchedCount(entry *pyval.Map) int {
	seen := map[string]bool{}
	for _, k := range []string{"before", "after"} {
		for _, it := range asList(mget(entry, k)) {
			p := "\x00none"
			if im := getMap(it); im != nil {
				if v, ok := im.Get("path"); ok && v != nil {
					p = pyval.Str(v)
				}
			}
			seen[p] = true
		}
	}
	return len(seen)
}

// PurgeCandidates mirrors _cmd_purge's candidate scan: archive dirs whose newer of
// archived_at (when the record is archived) and dir mtime is older than ttl days.
// ok=false means there is no archive directory.
func PurgeCandidates(ttlDays int64) ([]string, bool) {
	root := archiveDir()
	if !exists(root) {
		return nil, false
	}
	cutoff := float64(Now().UnixNano())/1e9 - float64(ttlDays*86400)
	usage := LoadUsage()
	ents, _ := os.ReadDir(root)
	var out []string
	for _, e := range ents {
		p := filepath.Join(root, e.Name())
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
			continue
		}
		mt := float64(st.ModTime().UnixNano()) / 1e9
		ts := mt
		rec := getMap(mget(usage, readSkillName(filepath.Join(p, "SKILL.md"), e.Name())))
		if rec != nil && mget(rec, "state") == StateArchived {
			if at, ok := parseISO(orNil(mget(rec, "archived_at"))); ok {
				if a := float64(at.UnixNano()) / 1e9; a > ts {
					ts = a
				}
			}
		}
		if ts < cutoff {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out, true
}

func orNil(v any) any {
	if !truthy(v) {
		return nil
	}
	return v
}

// PurgeArchived deletes one archived package and records a 'purge' ledger entry.
func PurgeArchived(p string, ttlDays int64) error {
	name := filepath.Base(p)
	before := CaptureBefore(p, true, name)
	if err := os.RemoveAll(p); err != nil {
		return err
	}
	AppendEntry("purge", name, before, nil, "user", m("ttl_days", ttlDays))
	return nil
}
