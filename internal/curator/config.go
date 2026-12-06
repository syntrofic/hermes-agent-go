package curator

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/skills"
)

// Official agent/curator.py defaults (v0.23.6).
const (
	DefaultIntervalHours    = 24 * 7
	DefaultMinIdleHours     = 2
	DefaultStaleAfterDays   = 14
	DefaultArchiveAfterDays = 30
	DefaultBackupKeep       = 2
	defaultLedgerMaxBytes   = 5 * 1024 * 1024
)

func skillsDir() string  { return filepath.Join(home.Dir(), "skills") }
func usageFile() string  { return filepath.Join(skillsDir(), ".usage.json") }
func archiveDir() string { return filepath.Join(skillsDir(), ".archive") }

// SkillsDir is the active profile's local skills root.
func SkillsDir() string { return skillsDir() }

// loadConfig is load_config_readonly() ({} when the file is unreadable).
func loadConfig() *pyval.Map {
	cfg, err := config.Load(home.ConfigPath())
	if err != nil || cfg == nil {
		return pyval.NewMap()
	}
	return cfg
}

// subdict is agent.curator._subdict.
func subdict(node any, keys ...string) *pyval.Map {
	for _, k := range keys {
		mp, ok := node.(*pyval.Map)
		if !ok || mp == nil {
			return pyval.NewMap()
		}
		node = mp.M[k]
	}
	if mp, ok := node.(*pyval.Map); ok && mp != nil {
		return mp
	}
	return pyval.NewMap()
}

func curatorCfg() *pyval.Map { return subdict(loadConfig(), "curator") }

func cfgGet(mp *pyval.Map, key string, def any) any {
	if v, ok := mp.Get(key); ok {
		return v
	}
	return def
}

// IsEnabled is curator.enabled (default on).
func IsEnabled() bool { return truthy(cfgGet(curatorCfg(), "enabled", true)) }

// configNumber is _config_number(key, default, int).
func configInt(key string, def int64) int64 {
	v := cfgGet(curatorCfg(), key, def)
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return def
		}
		return int64(x)
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(strings.ReplaceAll(x, "_", "")), 10, 64)
		if err != nil {
			return def
		}
		return n
	}
	n, ok := pyInt(v)
	if !ok {
		return def
	}
	return n
}

func configFloat(key string, def float64) float64 {
	v := cfgGet(curatorCfg(), key, def)
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return def
		}
		return f
	case nil:
		return def
	}
	n, ok := pyInt(v)
	if !ok {
		return def
	}
	return float64(n)
}

func boundedCount(key string, def int64) int64 {
	if v := configInt(key, def); v >= 1 {
		return v
	}
	return def
}

func IntervalHours() int64    { return boundedCount("interval_hours", DefaultIntervalHours) }
func MinIdleHours() float64   { return configFloat("min_idle_hours", DefaultMinIdleHours) }
func StaleAfterDays() int64   { return boundedCount("stale_after_days", DefaultStaleAfterDays) }
func ArchiveAfterDays() int64 { return boundedCount("archive_after_days", DefaultArchiveAfterDays) }
func Consolidate() bool       { return truthy(cfgGet(curatorCfg(), "consolidate", false)) }

// ArchiveTTLDays is int(cfg_get(config, "curator", "archive_ttl_days", default=0) or 0).
func ArchiveTTLDays() int64 {
	v := cfgGet(curatorCfg(), "archive_ttl_days", int64(0))
	if !truthy(v) {
		return 0
	}
	return configInt("archive_ttl_days", 0)
}

func pruneBuiltinsEnabled() bool {
	return truthy(cfgGet(curatorCfg(), "prune_builtins", false))
}

func backupCfg() *pyval.Map { return subdict(loadConfig(), "curator", "backup") }

// BackupEnabled is curator.backup.enabled (default on).
func BackupEnabled() bool { return truthy(cfgGet(backupCfg(), "enabled", true)) }

func backupKeep() int {
	v := cfgGet(backupCfg(), "keep", int64(DefaultBackupKeep))
	n, ok := pyInt(v)
	if s, isStr := v.(string); isStr {
		p, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		n, ok = p, err == nil
	}
	if !ok {
		return DefaultBackupKeep
	}
	if n < 1 {
		return 1
	}
	return int(n)
}

func skillsCfg(key string, def any) any {
	return cfgGet(subdict(loadConfig(), "skills"), key, def)
}

func ledgerEnabled() bool { return truthy(skillsCfg("ledger", true)) }

func ledgerMaxBytes() int64 {
	n, ok := pyInt(skillsCfg("ledger_max_bytes", int64(defaultLedgerMaxBytes)))
	if !ok {
		return defaultLedgerMaxBytes
	}
	return n
}

// scanOpts is the skills.* view the curator resolves roots with.
func scanOpts() skills.ScanOpts {
	return skills.LoadOptsFromConfig(skills.ScanOpts{HermesHome: home.Dir()})
}
