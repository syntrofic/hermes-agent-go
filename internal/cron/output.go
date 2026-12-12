package cron

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WriteRunOutput writes official cron/output/{job_id}/{timestamp}.md.
// Timestamp uses UTC compact form YYYYMMDDTHHMMSSZ. Delivery must NOT own this.
func (s *Store) WriteRunOutput(jobID, body string, at time.Time) (string, error) {
	if !safeComponent(jobID) {
		return "", fmt.Errorf("Invalid cron job id for output path: %q", jobID)
	}
	if at.IsZero() {
		at = s.now()
	}
	if err := s.EnsureDirs(); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(s.Dir())
	if err != nil {
		return "", err
	}
	defer root.Close()
	dir := filepath.Join("output", jobID)
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	stamp := at.UTC().Format("20060102T150405Z")
	path := filepath.Join(dir, stamp+".md")
	text := body
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := root.WriteFile(path, []byte(text), 0o600); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir(), path), nil
}

// OutputDir is <cron>/output.
func (s *Store) OutputDir() string {
	return filepath.Join(s.Dir(), "output")
}

// FormatOutputDoc builds a simple markdown body for a fire (official is richer;
// this keeps the path contract for TickExec).
func FormatOutputDoc(job Job, res RunResult, started, finished time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Cron run: %s (%s)\n\n", job.Name, job.ID)
	fmt.Fprintf(&b, "- started: %s\n- finished: %s\n- status: ", formatISO(started.UTC()), formatISO(finished.UTC()))
	if res.Error != "" {
		fmt.Fprintf(&b, "error\n- error: %s\n\n", res.Error)
	} else {
		b.WriteString("ok\n\n")
	}
	b.WriteString("## Output\n\n")
	b.WriteString(res.Output)
	if res.Output != "" && !strings.HasSuffix(res.Output, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}
