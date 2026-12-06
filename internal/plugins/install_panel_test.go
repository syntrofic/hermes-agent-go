package plugins

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatInstallPanelMatchesRecordedWidth(t *testing.T) {
	tmp := "/tmp/tmpABCDEFGH"
	home := filepath.Join(tmp, "u")
	hh := filepath.Join(home, ".hermes")
	ident := "file://" + tmp + "/bareplug.git"
	loc := filepath.Join(hh, "plugins", "bareplug")
	p := FormatInstallPanel(ident, loc)
	p = strings.ReplaceAll(strings.ReplaceAll(p, home, "<HOME>"), tmp, "<TMP>")
	wantTop := "╭───────────────────── ✓ Installed ──────────────────────╮"
	gotTop := strings.Split(strings.TrimPrefix(p, "\n"), "\n")[0]
	if gotTop != wantTop {
		t.Fatalf("top\n got %q\nwant %q\nfull %q", gotTop, wantTop, p)
	}
}
