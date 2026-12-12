package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/syntrofic/hermes-agent-go/internal/gateway"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func recoveryJSON(report map[string]any) (string, error) {
	raw, err := json.Marshal(report)
	if err != nil {
		return "", err
	}
	// Re-encode the structs as sorted objects, preserving 64-bit rowids and timestamps.
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var sorted map[string]any
	if err = dec.Decode(&sorted); err != nil {
		return "", err
	}
	return sessionReportJSON(sorted), nil
}

func writeRecoveryJSON(path, body string) (string, error) {
	parent, err := filepath.Abs(filepath.Dir(path))
	if err == nil {
		parent, err = filepath.EvalSymlinks(parent)
	}
	if err != nil {
		return "", err
	}
	dest := filepath.Join(parent, filepath.Base(path))
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	if _, err = f.WriteString(body); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return "", err
	}
	return dest, closeErr
}

func cmdSessionsRecover(c *Ctx) int {
	inspect, partial := boolArg(c, "inspect_only"), boolArg(c, "allow_partial")
	source, output, reportPath := strArg(c, "source"), strArg(c, "output"), strArg(c, "report")
	if !inspect && output != "" && reportPath == "" {
		reportPath = output + ".recovery.json"
	}
	usage := func(message string) int { fmt.Fprintln(c.Stdout, "Error:", message); return 2 }
	switch {
	case inspect && output != "":
		return usage("--output cannot be used with --inspect-only.")
	case inspect && partial:
		return usage("--allow-partial cannot be used with --inspect-only.")
	case !inspect && output == "":
		return usage("--output is required unless --inspect-only is used.")
	}
	if reportPath != "" {
		if _, err := os.Lstat(expandUser(reportPath)); !os.IsNotExist(err) {
			return usage("refusing to overwrite existing report: " + reportPath)
		}
	}
	opts := store.RecoveryOptions{Source: expandUser(source), Output: expandUser(output), WorkDir: expandUser(strArg(c, "work_dir")), InspectOnly: inspect, AllowPartial: partial, ChunkSize: intArg(c, "chunk_size", 1000)}
	fail := func(err error) int {
		fmt.Fprintf(c.Stdout, "Error: session recovery failed: %v\nThe supplied source database was not replaced or deleted.\n", err)
		return 1
	}
	if reportPath != "" {
		dest, err := store.ValidateRecoveryReport(expandUser(reportPath), opts.Source, opts.Output)
		if err != nil {
			return fail(err)
		}
		reportPath = dest
	}
	last := ""
	if !inspect {
		fmt.Fprintln(c.Stdout, "Recovering canonical session data into a new database…")
		if filepath.Base(opts.Output) == "state.db" && gateway.ProbeHome(filepath.Dir(opts.Output)).Running {
			return fail(fmt.Errorf("a gateway owns this profile; stop it before recovering to state.db"))
		}
		opts.Progress = func(table string, copied, total int64) {
			if last != table {
				if last != "" {
					fmt.Fprintln(c.Stdout)
				}
				fmt.Fprintf(c.Stdout, "  %s: ", table)
				last = table
			}
			suffix := ""
			if total >= 0 {
				suffix = "/" + indexNumber(total)
			}
			fmt.Fprintf(c.Stdout, "\r  %s: %s%s", table, indexNumber(copied), suffix)
		}
	}
	report, err := store.RecoverSessions(opts)
	if last != "" {
		fmt.Fprintln(c.Stdout)
	}
	if err != nil {
		return fail(err)
	}
	body, err := recoveryJSON(report)
	if err != nil {
		return fail(err)
	}
	if reportPath == "" {
		fmt.Fprint(c.Stdout, body)
	} else {
		path, err := writeRecoveryJSON(expandUser(reportPath), body)
		if err != nil {
			fmt.Fprintln(c.Stdout, "Error: could not write recovery report:", err)
			return 1
		}
		fmt.Fprintln(c.Stdout, "Recovery report:", path)
	}
	if inspect {
		if report["recoverable"] == true {
			return 0
		}
		return 1
	}
	if report["complete"] == true {
		fmt.Fprintf(c.Stdout, "✓ Recovered database verified at: %s\n  The active session database was not changed.\n  Review the JSON report before installing this database.\n", output)
		return 0
	}
	if partial && report["verified"] == true {
		verification, _ := report["verification"].(map[string]any)
		counts, _ := verification["table_counts"].(map[string]int64)
		fmt.Fprintf(c.Stdout, "✓ Partial recovery output verified at: %s\n  Recovered %s sessions and %s messages.\n", output, indexNumber(counts["sessions"]), indexNumber(counts["messages"]))
		fmt.Fprintln(c.Stdout, "  The active session database was not changed.\n  This output is incomplete. Review every skipped range and orphan count in the JSON report before installing it.")
		return 0
	}
	fmt.Fprintln(c.Stdout, "✗ Recovery output did not pass every verification check.\n  Do not install it. Review the JSON report for partial data or errors.")
	return 1
}

func init() { Register("sessions recover", cmdSessionsRecover) }
