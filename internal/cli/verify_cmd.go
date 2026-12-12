package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/codingctx"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/verify"
)

func init() { Register("verify", cmdVerify) }

func cmdVerify(c *Ctx) int {
	path := strArg(c, "path")
	if path == "" {
		path = "."
	}
	root := codingctx.Resolve(path)
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		fmt.Fprintf(c.Stderr, "error: not a directory: %s\n", root)
		return 2
	}
	asJSON := boolArg(c, "json")
	r, source := verify.LoadOrDetect(root)
	if r == nil {
		if asJSON {
			payload := pyval.NewMap()
			payload.Set("ok", false)
			payload.Set("error", "no-recipe")
			payload.Set("root", root)
			fmt.Fprintln(c.Stdout, jsonDumpsASCII(payload))
		} else {
			fmt.Fprintf(c.Stderr, "No recognizable project found at %s.\nCreate %s to define a recipe manually.\n", root, verify.ManifestPath(root))
		}
		return 1
	}
	if source == "detected" {
		r.MergeFacts(root)
	}
	port := intArg(c, "port", 0)
	if port != 0 {
		r.Port = &port
	}
	if boolArg(c, "save") {
		file, err := verify.Save(root, r)
		if err != nil {
			fmt.Fprintf(c.Stderr, "error: %s\n", err)
			return 1
		}
		if !asJSON {
			fmt.Fprintln(c.Stdout, "Saved manifest:", file)
		}
	}
	if boolArg(c, "detect_only") {
		value, _ := json.Marshal(r)
		item, _ := pyval.FromJSON(value)
		payload := pyval.NewMap()
		payload.Set("source", source)
		payload.Set("recipe", item)
		if asJSON {
			fmt.Fprintln(c.Stdout, jsonDumpsASCII(payload))
		} else {
			fmt.Fprintln(c.Stdout, asciiEscape(pyJSONIndent2(payload)))
		}
		return 0
	}
	opts := verify.Options{
		Phases: listArgStrings(c, "phase"), Port: port, SkipStart: boolArg(c, "skip_start"),
		PhaseTimeout: time.Duration(floatArg(c, "timeout", verify.DefaultPhaseTimeout.Seconds()) * float64(time.Second)),
		ReadyTimeout: time.Duration(floatArg(c, "ready_timeout", verify.DefaultReadyTimeout.Seconds()) * float64(time.Second)),
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	result := verify.Run(ctx, root, r, opts)
	_ = verify.Record(root, r, result, len(opts.Phases) > 0 || opts.SkipStart)
	if asJSON {
		value, _ := json.Marshal(result)
		raw, _ := pyval.FromJSON(value)
		payload := raw.(*pyval.Map)
		for _, phase := range payload.M["phases"].([]any) {
			verifyFloatDuration(phase)
		}
		verifyFloatDuration(payload.M["readiness"])
		payload.Set("source", source)
		fmt.Fprintln(c.Stdout, jsonDumpsASCII(payload))
	} else {
		printVerify(c.Stdout, r, source, result)
	}
	if result.OK {
		return 0
	}
	return 1
}

func verifyFloatDuration(raw any) {
	if item, ok := raw.(*pyval.Map); ok {
		if d, ok := item.M["duration"].(int64); ok {
			item.Set("duration", float64(d))
		}
	}
}

func printVerify(w io.Writer, r *verify.Recipe, source string, result verify.Result) {
	fmt.Fprintf(w, "Recipe: %s (%s) — source: %s\n\n", r.Name, r.Kind, source)
	width := 0
	for _, item := range result.Phases {
		width = max(width, len(item.Phase))
	}
	if len(result.Phases) == 0 {
		fmt.Fprintln(w, "  (no phases executed)")
	}
	for _, item := range result.Phases {
		status := "FAIL"
		if item.OK {
			status = "PASS"
		} else if item.TimedOut {
			status = "TIMEOUT"
		}
		fmt.Fprintf(w, "  %-*s  %-7s  %6.1fs  %s\n", width, item.Phase, status, item.Duration, item.Command)
	}
	if app := result.Readiness; app != nil {
		status := "FAIL"
		if app.Ready {
			status = "PASS"
		}
		fmt.Fprintf(w, "  %-*s  %-7s  %6.1fs  %s\n\nReadiness: %s -> %s\n", max(5, width), "start", status, app.Duration, *r.Start, app.URL, app.Status())
	}
	status := "FAILED"
	if result.OK {
		status = "OK"
	}
	fmt.Fprintln(w, "\nResult:", status)
	for _, item := range result.Phases {
		if !item.OK {
			fmt.Fprintf(w, "\n--- output tail: %s (%s) ---\n%s\n", item.Phase, item.Command, strings.TrimRight(item.Output, " \t\r\n"))
		}
	}
	if app := result.Readiness; app != nil && !app.Ready && app.Output != "" {
		fmt.Fprintf(w, "\n--- output tail: start ---\n%s\n", strings.TrimRight(app.Output, " \t\r\n"))
	}
}
