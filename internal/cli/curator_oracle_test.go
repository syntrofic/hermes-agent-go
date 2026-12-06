package cli

import "testing"

func TestCuratorBasicMatchOfficial(t *testing.T)   { replayOracleHomeSuite(t, "curator_basic.json") }
func TestCuratorArchiveMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "curator_archive.json") }
func TestCuratorBackupMatchOfficial(t *testing.T) { replayOracleHomeSuite(t, "curator_backup.json") }
func TestCuratorRunMatchOfficial(t *testing.T)    { replayOracleHomeSuite(t, "curator_run.json") }
