package config

import (
	"os"
)

// LatestVersion is DEFAULT_CONFIG["_config_version"].
func LatestVersion() int {
	v, ok := Defaults().M["_config_version"]
	if !ok {
		return 1
	}
	n := asInt(v, 1)
	if n == 0 {
		return 1
	}
	return n
}

// VersionStamp is read_config_version_stamp.
// found is false when the file is missing (treated as current/latest).
// present is false when the file exists but has no _config_version key.
func VersionStamp(path string) (stamp int, latest int, found, present bool, err error) {
	latest = LatestVersion()
	if _, e := os.Stat(path); os.IsNotExist(e) {
		return latest, latest, false, false, nil
	}
	user, err := LoadUser(path)
	if err != nil {
		return 0, latest, true, false, err
	}
	if _, ok := user.Get("_config_version"); !ok {
		return 0, latest, true, false, nil
	}
	return coerceVersion(user.M["_config_version"]), latest, true, true, nil
}

func coerceVersion(v any) int {
	n := asInt(v, 0)
	if n < 0 {
		return 0
	}
	return n
}

// CheckVersions is check_config_version: missing file → (latest, latest);
// existing file with no stamp → (0, latest).
func CheckVersions(path string) (current, latest int, err error) {
	stamp, latest, found, present, err := VersionStamp(path)
	if err != nil {
		return 0, latest, err
	}
	if !found {
		return latest, latest, nil
	}
	if !present {
		return 0, latest, nil
	}
	return stamp, latest, nil
}

// SupportFloorVersion is hermes_cli.config_migrations.SUPPORT_FLOOR_VERSION.
const SupportFloorVersion = 12
