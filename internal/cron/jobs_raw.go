package cron

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

// LoadJobsRaw returns the jobs list as generic maps (official load_jobs shape
// for skill-ref rewriting / curator). Missing file → empty list. Uses the same
// WithJobsLock as typed Load/Save.
func (s *Store) LoadJobsRaw() ([]map[string]any, error) {
	var out []map[string]any
	err := s.WithJobsLock(func() error {
		var err error
		out, err = s.loadJobsRawUnlocked()
		return err
	})
	return out, err
}

// SaveJobsRaw writes {"jobs": jobs, "updated_at": ...} under WithJobsLock.
// Preserves no top-level keys beyond jobs/updated_at (call RewriteJobsRaw to
// mutate in place while keeping other top-level fields).
func (s *Store) SaveJobsRaw(jobs []map[string]any) error {
	return s.WithJobsLock(func() error {
		return s.saveJobsRawUnlocked(jobs, nil)
	})
}

// RewriteJobsRaw loads the raw document under one lock, runs fn, and saves.
// fn may mutate the jobs slice; returning a new slice replaces it. Top-level
// keys other than jobs/updated_at are preserved.
func (s *Store) RewriteJobsRaw(fn func(jobs []map[string]any) ([]map[string]any, error)) error {
	return s.WithJobsLock(func() error {
		doc, err := s.loadRawDocUnlocked()
		if err != nil {
			return err
		}
		jobs, err := jobsFromDoc(doc)
		if err != nil {
			return err
		}
		next, err := fn(jobs)
		if err != nil {
			return err
		}
		return s.saveJobsRawUnlocked(next, doc)
	})
}

func (s *Store) loadJobsRawUnlocked() ([]map[string]any, error) {
	doc, err := s.loadRawDocUnlocked()
	if err != nil {
		return nil, err
	}
	return jobsFromDoc(doc)
}

func (s *Store) loadRawDocUnlocked() (map[string]any, error) {
	if err := s.EnsureDirs(); err != nil {
		return nil, err
	}
	path := s.JobsPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{"jobs": []any{}}, nil
	}
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	text := string(raw)
	if !utf8Valid(text) {
		text = strings.ToValidUTF8(text, "\ufffd")
		raw = []byte(text)
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("corrupt jobs.json: %w", err)
	}
	switch t := v.(type) {
	case map[string]any:
		return t, nil
	case []any:
		return map[string]any{"jobs": t}, nil
	default:
		return nil, fmt.Errorf("corrupt jobs.json: expected object or list, got %T", v)
	}
}

func jobsFromDoc(doc map[string]any) ([]map[string]any, error) {
	raw, ok := doc["jobs"]
	if !ok || raw == nil {
		return []map[string]any{}, nil
	}
	switch t := raw.(type) {
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, e := range t {
			m, ok := e.(map[string]any)
			if !ok {
				continue // skip non-objects (official drops junk)
			}
			out = append(out, m)
		}
		return out, nil
	case []map[string]any:
		return t, nil
	default:
		return nil, fmt.Errorf("corrupt jobs.json: 'jobs' is %T", raw)
	}
}

func (s *Store) saveJobsRawUnlocked(jobs []map[string]any, base map[string]any) error {
	if err := s.EnsureDirs(); err != nil {
		return err
	}
	doc := map[string]any{}
	if base != nil {
		for k, v := range base {
			if k == "jobs" || k == "updated_at" {
				continue
			}
			doc[k] = v
		}
	}
	list := make([]any, len(jobs))
	for i, j := range jobs {
		list[i] = j
	}
	doc["jobs"] = list
	doc["updated_at"] = formatISO(s.now().UTC())
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := s.JobsPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, jobsFileMode); err != nil {
		return err
	}
	_ = os.Chmod(tmp, jobsFileMode)
	return os.Rename(tmp, s.JobsPath())
}

func utf8Valid(s string) bool {
	return strings.ToValidUTF8(s, "") == s
}
