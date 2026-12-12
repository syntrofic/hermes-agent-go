package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func init() {
	Register("sessions repair", cmdSessionsRepair)
	Register("sessions optimize-storage", withSessionWriter(optimizeSessionStorage))
	Register("sessions set-journal-mode", cmdSessionsSetJournalMode)
	Register("sessions optimize", withSessionWriter(optimizeSessions))
}

func cmdSessionsSetJournalMode(c *Ctx) int {
	path := strArg(c, "db")
	if path == "" {
		path = store.DefaultPath(home.Dir())
	}
	if !store.Exists(path) {
		fmt.Fprintf(c.Stdout, "No database at %s (nothing to convert).\n", path)
		return 1
	}
	mode := strArg(c, "mode")
	before, err := store.SetJournalMode(path, mode, boolArg(c, "force"))
	if err != nil {
		fmt.Fprintln(c.Stdout, "✗", err)
		return 1
	}
	if before == mode {
		fmt.Fprintf(c.Stdout, "✓ %s is already journal_mode=%s.\n", path, mode)
		return 0
	}
	fmt.Fprintf(c.Stdout, "✓ %s: journal_mode %s → %s (header verified).\n", path, before, mode)
	if cfg := store.ConfiguredJournalMode(); cfg != mode {
		fmt.Fprintf(c.Stdout, "  Note: config.yaml has database.journal_mode: %s — the next open would switch the file back. Set `database.journal_mode: %s` in config.yaml to keep it.\n", cfg, mode)
	}
	return 0
}

func sessionStoreSize(path string) int64 {
	if st, err := os.Stat(path); err == nil {
		return st.Size()
	}
	return 0
}

func reportSessionSize(c *Ctx, db *store.DB, before int64, prefix string) {
	var after int64
	if err := db.SQL.QueryRow("SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&after); err != nil {
		after = sessionStoreSize(db.Path)
	}
	desc, delta := "reclaimed", before-after
	if delta < 0 {
		desc, delta = "grew by", -delta
	}
	fmt.Fprintf(c.Stdout, "%sDatabase size: %.1f MB -> %.1f MB (%s %.1f MB)\n", prefix, float64(before)/1048576, float64(after)/1048576, desc, float64(delta)/1048576)
}

func optimizeSessions(c *Ctx, db *store.DB) (int, error) {
	if !boolArg(c, "force") {
		if reason := store.MaintenanceRefusal(db.Path, "optimize"); reason != "" {
			fmt.Fprintln(c.Stdout, reason)
			return 1, nil
		}
	}
	before := sessionStoreSize(db.Path)
	fmt.Fprintln(c.Stdout, "Optimizing session store (FTS merge + VACUUM)…")
	n, err := db.Vacuum()
	if err != nil {
		return 1, fmt.Errorf("optimization failed: %w", err)
	}
	fmt.Fprintf(c.Stdout, "Optimized %d FTS index(es).\n", n)
	reportSessionSize(c, db, before, "")
	return 0, nil
}

func indexNumber(n int64) string {
	digits := strconv.FormatInt(n, 10)
	for i := len(digits) - 3; i > 0; i -= 3 {
		digits = digits[:i] + "," + digits[i:]
	}
	return digits
}

func optimizeSessionStorage(c *Ctx, db *store.DB) (int, error) {
	if !boolArg(c, "force") {
		if reason := store.MaintenanceRefusal(db.Path, "optimize-storage"); reason != "" {
			fmt.Fprintln(c.Stdout, reason)
			return 1, nil
		}
	}
	available, err := db.FTSOptimizeAvailable()
	if err != nil {
		return 1, err
	}
	if !available {
		fmt.Fprintln(c.Stdout, "Search index is already on the compact layout — nothing to do.")
		return 0, nil
	}
	before := sessionStoreSize(db.Path)
	vacuum := !boolArg(c, "no_vacuum")
	need, label := before, " incl. VACUUM"
	if !vacuum {
		need, label = int64(float64(before)*.3), ""
	}
	fmt.Fprintf(c.Stdout, "Search-index optimization for %s\n  Current database size: %.1f MB\n", db.Path, float64(before)/1048576)
	if free, err := store.FreeDisk(filepath.Dir(db.Path)); err == nil {
		fmt.Fprintf(c.Stdout, "  Free disk: %.0f MB (need ~%.0f MB to complete%s)\n", float64(free)/1048576, float64(need)/1048576, label)
		if free < need {
			fmt.Fprintln(c.Stdout, "\n⚠ Not enough free disk to complete safely. Free up space, or run with --no-vacuum (rebuilds the index but doesn't reclaim space until a later VACUUM).")
			return 1, nil
		}
	}
	if before > 500*1048576 {
		fmt.Fprintln(c.Stdout, "  This may take a while on a large database. It runs in the foreground with progress below; safe to Ctrl-C and re-run (it resumes).")
	}
	if !boolArg(c, "yes") {
		if code := confirmOrExitCode(c, "Proceed? [y/N] "); code >= 0 {
			return code, nil
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	fmt.Fprintln(c.Stdout, "Optimizing search-index storage…")
	key, last := "", ""
	closeLine := func() {
		if last != "" {
			fmt.Fprintln(c.Stdout)
			last = ""
		}
	}
	result, err := db.OptimizeFTS(ctx, vacuum, func(p store.OptimizeProgress) {
		if key != p.Phase+p.Table {
			closeLine()
			key = p.Phase + p.Table
		}
		percent := int64(100)
		if p.Total > 0 {
			percent = min(100, p.Indexed*100/p.Total)
		}
		counts := fmt.Sprintf("%3d%% (%s/%s", percent, indexNumber(p.Indexed), indexNumber(p.Total))
		var line string
		switch p.Phase {
		case "backfill":
			if p.Total == 0 {
				return
			}
			line = "  Rebuilding index: " + counts + " messages)"
		case "teardown":
			line = fmt.Sprintf("  Reclaiming old index: table %d/%d (%s) %s rows)", p.TableIndex, p.TableCount, strings.TrimPrefix(p.Table, "fts_v22_trash_"), counts)
		case "vacuum":
			var size, estimated float64
			_ = db.SQL.QueryRow("SELECT page_count*page_size/1048576.0,(page_count-freelist_count)*page_size/1048576.0 FROM pragma_page_count(),pragma_page_size(),pragma_freelist_count()").Scan(&size, &estimated)
			line = fmt.Sprintf("  Compacting database (VACUUM): 0m 00s elapsed, %.1f MB → ~%.1f MB", size, estimated)
		}
		if p.Paced {
			line += " — paced: another process is using the database"
		}
		if line == last {
			return
		}
		fmt.Fprint(c.Stdout, "\r", line, strings.Repeat(" ", max(0, utf8.RuneCountInString(last)-utf8.RuneCountInString(line))))
		last = line
	})
	closeLine()
	if ctx.Err() != nil {
		fmt.Fprintln(c.Stdout, "Interrupted — no data was lost; re-run to resume.")
		return 130, nil
	}
	if err != nil {
		fmt.Fprintf(c.Stdout, "Error: optimization failed: %v\nNo data was lost. Re-run to resume.\n", err)
		return 1, nil
	}
	fmt.Fprintln(c.Stdout, "✓ Search index optimized.")
	reportSessionSize(c, db, before, "  ")
	if result.VacuumSkipped {
		fmt.Fprintln(c.Stdout, "  (VACUUM skipped: another process is using the database. Re-run `hermes sessions optimize` with it closed to reclaim freed space.)")
	} else if result.VacuumFailed {
		fmt.Fprintln(c.Stdout, "  (VACUUM was skipped or failed — run `hermes sessions optimize` later to reclaim freed space.)")
	}
	return 0, nil
}

func cmdSessionsRepair(c *Ctx) int {
	path := store.DefaultPath(home.Dir())
	if !store.Exists(path) {
		fmt.Fprintf(c.Stdout, "No session database at %s (nothing to repair).\n", path)
		return 0
	}
	report, err := store.CheckSessionStore(path)
	if err != nil {
		fmt.Fprintf(c.Stdout, "✗ Could not check %s: %v\n", path, err)
		return 1
	}
	if report.Reason == "" {
		fmt.Fprintf(c.Stdout, "✓ %s opens cleanly — no repair needed.\n", path)
		return 0
	}
	fmt.Fprintf(c.Stdout, "✗ %s does not open cleanly: %s\n", path, report.Reason)
	if boolArg(c, "check_only") {
		return 1
	}
	fmt.Fprintln(c.Stdout, "Repairing (a backup copy is made first)…")
	report, err = store.RepairSessionStore(path, report, !boolArg(c, "no_backup"))
	if err == nil {
		if report.Backup != "" {
			fmt.Fprintln(c.Stdout, "  backup:", report.Backup)
		}
		fmt.Fprintln(c.Stdout, "  strategy:", report.Strategy)
		fmt.Fprintf(c.Stdout, "✓ Repaired — %d sessions recovered.\n", report.Sessions)
		return 0
	}
	fmt.Fprintln(c.Stdout, "✗ Repair failed:", err)
	source := path
	if report.Backup != "" {
		fmt.Fprintln(c.Stdout, "  A backup is preserved at:", report.Backup)
		source = report.Backup
	}
	if !report.Drift {
		fmt.Fprintln(c.Stdout, "  Keep state.db and the backup; do not delete them.")
		fmt.Fprintln(c.Stdout, "\n  Next step — offline recovery (never modifies the source):")
		fmt.Fprintf(c.Stdout, "    hermes sessions recover --source %s \\\n        --inspect-only\n", source)
		fmt.Fprintln(c.Stdout, "  If that reports the data is recoverable, rebuild it into\n  a NEW database (the active one is left untouched):")
		fmt.Fprintf(c.Stdout, "    hermes sessions recover --source %s \\\n        --output recovered-state.db\n", source)
	}
	return 1
}
