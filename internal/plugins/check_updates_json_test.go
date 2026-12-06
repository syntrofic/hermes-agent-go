package plugins

import (
	"testing"
)

func TestFormatCheckUpdatesJSONOrder(t *testing.T) {
	got := FormatCheckUpdatesJSON([]CheckResult{{
		Name: "manualplug", Klass: "manual", Reason: "no provenance; not auto-updatable",
	}})
	want := "[\n  {\n    \"name\": \"manualplug\",\n    \"class\": \"manual\",\n    \"current\": null,\n    \"latest\": null,\n    \"update_available\": null,\n    \"needs_fixing\": null,\n    \"min_hermes\": null,\n    \"reason\": \"no provenance; not auto-updatable\"\n  }\n]\n"
	if got != want {
		t.Fatalf("len got=%d want=%d\ngot=%q\nwant=%q", len(got), len(want), got, want)
	}
}
