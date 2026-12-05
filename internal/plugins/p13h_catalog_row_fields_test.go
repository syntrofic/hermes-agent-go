package plugins

import "testing"

func TestCatalogInstallRecordFromBlock(t *testing.T) {
	if CatalogInstallRecordFromBlock(nil) != nil || CatalogInstallRecordFromBlock(map[string]any{}) != nil {
		t.Fatal("empty")
	}
	got := CatalogInstallRecordFromBlock(map[string]any{
		"name": "testonly-x",
		"repo": "https://example.invalid/TESTONLY/x.git",
		"sha":  "AAAAAAAAAaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"pin":  "tag-object",
	})
	if got["catalog_name"] != "testonly-x" || got["tier"] != "community" {
		t.Fatalf("%#v", got)
	}
	if got["sha"] != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || got["pin"] != "tag-object" {
		t.Fatalf("%#v", got)
	}
}

func TestCatalogRowFieldsNoSidecar(t *testing.T) {
	if len(CatalogRowFields(nil, nil, nil)) != 0 {
		t.Fatal("empty")
	}
}

func TestCatalogRowFieldsAtPin(t *testing.T) {
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sidecar := CatalogInstallRecordFromBlock(map[string]any{
		"name": "testonly-x", "tier": "official", "sha": sha, "pin": sha,
	})
	pins := map[string]string{"testonly-x": sha}
	vers := map[string]string{"testonly-x": "1.2.0"}
	row := CatalogRowFields(sidecar, pins, vers)
	if row["catalog_name"] != "testonly-x" || row["catalog_tier"] != "official" {
		t.Fatalf("%#v", row)
	}
	if row["installed_sha"] != sha || row["catalog_sha"] != sha || row["catalog_version"] != "1.2.0" {
		t.Fatalf("%#v", row)
	}
	if row["update_available"] != false {
		t.Fatalf("at pin: %#v", row["update_available"])
	}
}

func TestCatalogRowFieldsUpdateAvailableAndNullVersion(t *testing.T) {
	installed := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	pin := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sidecar := CatalogInstallRecordFromBlock(map[string]any{
		"name": "testonly-y", "sha": installed, "pin": installed,
	})
	row := CatalogRowFields(sidecar, map[string]string{"testonly-y": pin}, map[string]string{})
	if row["catalog_version"] != nil {
		t.Fatalf("want null version: %#v", row["catalog_version"])
	}
	if row["update_available"] != true {
		t.Fatalf("off pin: %#v", row)
	}
}
