package cron

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const (
	jobsFileName    = "jobs.json"
	jobsFileMode    = 0o600
	jobsDirMode     = 0o700
	outputDirName   = "output"
	heartbeatName   = "ticker_heartbeat"
	lastSuccessName = "ticker_last_success"
)

// File is official jobs.json: {"jobs":[...],"updated_at": iso}.
type File struct {
	Jobs      []Job  `json:"jobs"`
	UpdatedAt string `json:"updated_at"`
	// Extra preserves unknown top-level jobs.json keys.
	Extra map[string]json.RawMessage `json:"-"`
}

// Job is official create_job / jobs.json record shape (P8a subset).
type Job struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Prompt          string   `json:"prompt"`
	Skills          []string `json:"skills"`
	Skill           any      `json:"skill"`
	Model           any      `json:"model"`
	Provider        any      `json:"provider"`
	BaseURL         any      `json:"base_url"`
	Script          any      `json:"script"`
	NoAgent         bool     `json:"no_agent"`
	MonitorScript   any      `json:"monitor_script"`
	MonitorURL      any      `json:"monitor_url"`
	MonitorState    any      `json:"monitor_state"`
	Schedule        Schedule `json:"schedule"`
	ScheduleDisplay string   `json:"schedule_display"`
	Repeat          Repeat   `json:"repeat"`
	Enabled         bool     `json:"enabled"`
	State           string   `json:"state"`
	PausedAt        any      `json:"paused_at"`
	PausedReason    any      `json:"paused_reason"`
	CreatedAt       string   `json:"created_at"`
	NextRunAt       any      `json:"next_run_at"`
	LastRunAt       any      `json:"last_run_at"`
	LastStatus      any      `json:"last_status"`
	LastError       any      `json:"last_error"`
	Deliver         string   `json:"deliver"`
	Origin          any      `json:"origin"`
	Workdir         any      `json:"workdir"`
	Timezone        any      `json:"timezone,omitempty"`
	GraceMinutes    any      `json:"grace_minutes,omitempty"`
	// At-most-once / manual-run fields (official jobs.json). Unknown extras are
	// not yet round-tripped; lane 02 may widen typed Load/Save.
	FireClaim            any `json:"fire_claim,omitempty"`
	RunClaim             any `json:"run_claim,omitempty"`
	ManualRunAt          any `json:"manual_run_at,omitempty"`
	ManualRunRestoreAt   any `json:"manual_run_restore_at,omitempty"`
	ManualRunPrompt      any `json:"manual_run_prompt,omitempty"`
	CanonicalCompletions any `json:"canonical_completions,omitempty"`
	// Extra preserves unknown jobs.json keys across typed Load/Save.
	Extra map[string]json.RawMessage `json:"-"`
}

// Repeat is official {"times": N|null, "completed": 0}. times null = forever.
type Repeat struct {
	Times     *int `json:"times"`
	Completed int  `json:"completed"`
}

// CreateOpts is official create_job input (CLI/tool subset).
type CreateOpts struct {
	// Initial applies optional job settings before the first save, so that the
	// scheduler never observes a half-created job or an unvalidated change.
	Initial         *EditOptions
	Prompt          string
	Name            string
	Schedule        string
	Skills          []string
	EnabledToolsets []string // nil inherits the config. A non-nil empty list permits no tools.
	CatchUp         *bool
	Model           string
	Provider        string
	Deliver         string
	Script          string
	Workdir         string
	Timezone        string
	GraceMinutes    *int
	NoAgent         bool
	Paused          bool
	PausedReason    string
	MonitorScript   string
	MonitorURL      string
	Origin          string
	Now             time.Time
	Location        *time.Location
}

type Store struct {
	Home     string
	Now      func() time.Time
	Location *time.Location
}

func NewStore(hermesHome string) *Store {
	return &Store{Home: hermesHome}
}

func (s *Store) loc() *time.Location {
	if s.Location != nil {
		return s.Location
	}
	return time.UTC
}

func (s *Store) now() time.Time {
	var t time.Time
	if s.Now != nil {
		t = s.Now()
	} else {
		t = time.Now()
	}
	return t.In(s.loc())
}

func (s *Store) Dir() string {
	return filepath.Join(s.Home, "cron")
}

func (s *Store) JobsPath() string {
	return filepath.Join(s.Dir(), jobsFileName)
}

func (s *Store) EnsureDirs() error {
	if err := os.MkdirAll(s.Dir(), jobsDirMode); err != nil {
		return err
	}
	_ = os.Chmod(s.Dir(), jobsDirMode)
	out := filepath.Join(s.Dir(), outputDirName)
	if err := os.MkdirAll(out, jobsDirMode); err != nil {
		return err
	}
	_ = os.Chmod(out, jobsDirMode)
	return nil
}

// Load reads jobs.json under WithJobsLock (reentrant). Unknown job keys are
// preserved on each Job.Extra so a later Save does not strip them.
func (s *Store) Load() (File, error) {
	var f File
	err := s.WithJobsLock(func() error {
		var err error
		f, err = s.loadUnlocked()
		return err
	})
	return f, err
}

func (s *Store) loadUnlocked() (File, error) {
	if err := s.EnsureDirs(); err != nil {
		return File{}, err
	}
	path := s.JobsPath()
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{Jobs: []Job{}}, nil
	}
	if err != nil {
		return File{}, err
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		// bare list repair
		var list []json.RawMessage
		if err2 := json.Unmarshal(raw, &list); err2 != nil {
			return File{}, fmt.Errorf("corrupt jobs.json: %w", err)
		}
		jobs := make([]Job, 0, len(list))
		for _, item := range list {
			var j Job
			if err := unmarshalJob(item, &j); err != nil {
				continue
			}
			jobs = append(jobs, j)
		}
		return File{Jobs: jobs}, nil
	}
	var jobs []Job
	if jr, ok := doc["jobs"]; ok && string(jr) != "null" {
		var items []json.RawMessage
		if err := json.Unmarshal(jr, &items); err != nil {
			return File{}, fmt.Errorf("corrupt jobs.json jobs: %w", err)
		}
		jobs = make([]Job, 0, len(items))
		for _, item := range items {
			var j Job
			if err := unmarshalJob(item, &j); err != nil {
				continue
			}
			jobs = append(jobs, j)
		}
	}
	if jobs == nil {
		jobs = []Job{}
	}
	f := File{Jobs: jobs}
	if ua, ok := doc["updated_at"]; ok {
		_ = json.Unmarshal(ua, &f.UpdatedAt)
	}
	// Preserve other top-level keys on File.Extra
	extra := map[string]json.RawMessage{}
	for k, v := range doc {
		if k == "jobs" || k == "updated_at" {
			continue
		}
		extra[k] = v
	}
	f.Extra = extra
	return f, nil
}

// Save writes jobs.json under WithJobsLock (reentrant), merging Job.Extra and
// File.Extra so unknown fields survive.
func (s *Store) Save(f File) error {
	return s.WithJobsLock(func() error {
		return s.saveUnlocked(f)
	})
}

func (s *Store) saveUnlocked(f File) error {
	if err := s.EnsureDirs(); err != nil {
		return err
	}
	f.UpdatedAt = formatISO(s.now().UTC())
	jobsRaw := make([]json.RawMessage, 0, len(f.Jobs))
	for _, j := range f.Jobs {
		b, err := marshalJob(j)
		if err != nil {
			return err
		}
		jobsRaw = append(jobsRaw, b)
	}
	doc := map[string]json.RawMessage{}
	for k, v := range f.Extra {
		if k == "jobs" || k == "updated_at" {
			continue
		}
		doc[k] = v
	}
	jb, err := json.Marshal(jobsRaw)
	if err != nil {
		return err
	}
	doc["jobs"] = jb
	ua, err := json.Marshal(f.UpdatedAt)
	if err != nil {
		return err
	}
	doc["updated_at"] = ua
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

func newJobID() string {
	var b [6]byte
	if _, err := io.ReadFull(rand.Reader, b[:]); err != nil {
		// Extremely unlikely; still produce 12 hex chars.
		return fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff)
	}
	return hex.EncodeToString(b[:])
}

func sanitizeName(name, prompt, script, fallbackID string) string {
	name = strings.TrimSpace(name)
	if name != "" {
		return name
	}
	src := strings.TrimSpace(prompt)
	if src == "" {
		src = strings.TrimSpace(script)
	}
	if src == "" {
		return "job-" + fallbackID
	}
	var b strings.Builder
	for _, r := range src {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == ' ' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte(' ')
		}
		if b.Len() >= 40 {
			break
		}
	}
	out := strings.Join(strings.Fields(strings.TrimSpace(b.String())), " ")
	if out == "" {
		return "job-" + fallbackID
	}
	return out
}

func (s *Store) Create(opts CreateOpts) (Job, error) {
	prompt := strings.TrimSpace(opts.Prompt)
	script := strings.TrimSpace(opts.Script)
	monitorScript := strings.TrimSpace(opts.MonitorScript)
	monitorURL := strings.TrimSpace(opts.MonitorURL)
	if prompt == "" && script == "" && len(opts.Skills) == 0 {
		return Job{}, errors.New(EmptyPayloadError)
	}
	if opts.NoAgent && script == "" {
		return Job{}, errors.New(NoAgentNeedsScript)
	}
	if monitorScript != "" && monitorURL != "" {
		return Job{}, MonitorExclusiveError()
	}
	if opts.NoAgent && (monitorScript != "" || monitorURL != "") {
		return Job{}, MonitorNoAgentError()
	}
	now := opts.Now
	if now.IsZero() {
		now = s.now()
	} else {
		now = now.In(s.loc())
	}
	loc := opts.Location
	if loc == nil {
		loc = s.loc()
	}

	sched, err := ParseSchedule(opts.Schedule, now, loc)
	if err != nil {
		return Job{}, err
	}
	if opts.GraceMinutes != nil && sched.Kind != "cron" {
		return Job{}, GraceMinutesCronOnlyError()
	}

	next, past := NextRun(sched, now, loc)
	if past {
		return Job{}, OneshotPastGraceError(sched.RunAt)
	}
	if next == "" {
		return Job{}, InvalidScheduleError(opts.Schedule)
	}

	if script != "" {
		if err := ValidateScriptPath(s.Home, script, true); err != nil {
			return Job{}, err
		}
	}
	if monitorScript != "" {
		if err := ValidateScriptPath(s.Home, monitorScript, true); err != nil {
			return Job{}, err
		}
	}
	workdir := ""
	if strings.TrimSpace(opts.Workdir) != "" {
		wd, err := ValidateWorkdir(opts.Workdir)
		if err != nil {
			return Job{}, err
		}
		workdir = wd
	}
	if err := CheckGatewayLifecycle(prompt, script, s.Home); err != nil {
		return Job{}, err
	}

	id := newJobID()
	name := sanitizeName(opts.Name, prompt, script, id)
	var times *int
	if sched.Kind == "once" {
		one := 1
		times = &one
	}
	deliver := strings.TrimSpace(opts.Deliver)
	if deliver == "" {
		if strings.TrimSpace(opts.Origin) != "" {
			deliver = "origin"
		} else {
			deliver = "local"
		}
	}
	var origin any
	if strings.TrimSpace(opts.Origin) != "" {
		origin = strings.TrimSpace(opts.Origin)
	}
	skills := opts.Skills
	if skills == nil {
		skills = []string{}
	}
	var skill any
	if len(skills) > 0 {
		skill = skills[0]
	}

	state := "scheduled"
	enabled := true
	var pausedAt any
	var pausedReason any
	var nextVal any = next
	if opts.Paused {
		enabled = false
		state = "paused"
		pausedAt = formatISO(now.UTC())
		pausedReason = "Created paused; awaiting operator approval."
		if opts.PausedReason != "" {
			pausedReason = opts.PausedReason
		}
		nextVal = nil
	}

	var model any
	if strings.TrimSpace(opts.Model) != "" {
		model = opts.Model
	}
	var provider any
	if strings.TrimSpace(opts.Provider) != "" {
		provider = opts.Provider
	}
	var scriptVal any
	if script != "" {
		scriptVal = script
	}
	var workdirVal any
	if workdir != "" {
		workdirVal = workdir
	}
	var monScript any
	if monitorScript != "" {
		monScript = monitorScript
	}
	var monURL any
	if monitorURL != "" {
		monURL = monitorURL
	}

	job := Job{
		ID:              id,
		Name:            name,
		Prompt:          prompt,
		Skills:          skills,
		Skill:           skill,
		Model:           model,
		Provider:        provider,
		Script:          scriptVal,
		NoAgent:         opts.NoAgent,
		MonitorScript:   monScript,
		MonitorURL:      monURL,
		Schedule:        sched,
		ScheduleDisplay: sched.Display,
		Repeat:          Repeat{Times: times, Completed: 0},
		Enabled:         enabled,
		State:           state,
		PausedAt:        pausedAt,
		PausedReason:    pausedReason,
		CreatedAt:       formatISO(now.UTC()),
		NextRunAt:       nextVal,
		Deliver:         deliver,
		Origin:          origin,
		Workdir:         workdirVal,
	}
	if strings.TrimSpace(opts.Timezone) != "" {
		job.Timezone = strings.TrimSpace(opts.Timezone)
	}
	if opts.GraceMinutes != nil {
		job.GraceMinutes = *opts.GraceMinutes
	}

	if opts.EnabledToolsets != nil || opts.CatchUp != nil {
		job.Extra = make(map[string]json.RawMessage)
		if opts.EnabledToolsets != nil {
			job.Extra["enabled_toolsets"], _ = json.Marshal(opts.EnabledToolsets)
		}
		if opts.CatchUp != nil {
			job.Extra["catch_up"], _ = json.Marshal(*opts.CatchUp)
		}
	}
	if opts.Initial != nil {
		record, err := job.Record()
		if err != nil {
			return Job{}, err
		}
		if err = s.applyEdit(record, *opts.Initial); err != nil {
			return Job{}, err
		}
		data, err := json.Marshal(record)
		if err != nil {
			return Job{}, err
		}
		if err = unmarshalJob(data, &job); err != nil {
			return Job{}, err
		}
	}
	err = s.WithJobsLock(func() error {
		f, err := s.Load()
		if err != nil {
			return err
		}
		f.Jobs = append(f.Jobs, job)
		return s.Save(f)
	})
	if err != nil {
		return Job{}, err
	}
	return job, nil
}

func (s *Store) List() ([]Job, error) {
	f, err := s.Load()
	if err != nil {
		return nil, err
	}
	return f.Jobs, nil
}

func (s *Store) Get(id string) (Job, error) {
	f, err := s.Load()
	if err != nil {
		return Job{}, err
	}
	for _, j := range f.Jobs {
		if j.ID == id {
			return j, nil
		}
	}
	return Job{}, JobNotFoundError(id)
}

// Resolve is official resolve_job_ref: exact ID, then a unique case-insensitive name.
func (s *Store) Resolve(ref string) (Job, error) {
	f, err := s.Load()
	if err != nil {
		return Job{}, err
	}
	return resolveIn(f.Jobs, ref)
}

func resolveIn(jobs []Job, ref string) (Job, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return Job{}, JobNotFoundToolError(ref)
	}
	for _, j := range jobs {
		if j.ID == ref {
			return j, nil
		}
	}
	lower := strings.ToLower(ref)
	var names []Job
	for _, j := range jobs {
		if strings.ToLower(j.Name) == lower {
			names = append(names, j)
		}
	}
	if len(names) == 1 {
		return names[0], nil
	}
	if len(names) > 1 {
		ids := make([]string, 0, len(names))
		for _, j := range names {
			ids = append(ids, j.ID)
		}
		return Job{}, AmbiguousJobError(ref, ids)
	}
	return Job{}, JobNotFoundToolError(ref)
}

func (s *Store) update(id string, fn func(*Job) error) (Job, error) {
	f, err := s.Load()
	if err != nil {
		return Job{}, err
	}
	for i := range f.Jobs {
		if f.Jobs[i].ID != id {
			continue
		}
		if err := fn(&f.Jobs[i]); err != nil {
			return Job{}, err
		}
		if err := s.Save(f); err != nil {
			return Job{}, err
		}
		return f.Jobs[i], nil
	}
	return Job{}, JobNotFoundError(id)
}

func (s *Store) Pause(ref string) (Job, error) {
	job, err := s.Resolve(ref)
	if err != nil {
		return Job{}, err
	}
	return s.update(job.ID, func(j *Job) error {
		j.Enabled = false
		j.State = "paused"
		j.PausedAt = formatISO(s.now().UTC())
		return nil
	})
}

func (s *Store) Resume(ref string) (Job, error) {
	job, err := s.Resolve(ref)
	if err != nil {
		return Job{}, err
	}
	return s.update(job.ID, func(j *Job) error {
		now := s.now()
		loc := jobLocation(*j, s.loc())
		stored := JobNextRun(*j)
		// Official: a recurring job paused across a slot keeps a past next_run_at
		// due rather than silently re-anchoring. One-shots and future instants
		// (and jobs created paused with a null next_run_at) recompute from now.
		keepStored := false
		if (j.Schedule.Kind == "cron" || j.Schedule.Kind == "interval") && stored != "" {
			if dt, err := parseISO(stored, loc); err == nil && !dt.After(now) {
				keepStored = true
			}
		}
		if !keepStored {
			next, past := NextRun(j.Schedule, now, loc)
			if (past || next == "") && j.Schedule.Kind == "once" {
				runAt := j.Schedule.RunAt
				if runAt == "" {
					runAt = stored
				}
				return ResumeOneshotPastError(runAt)
			}
			if next == "" {
				return InvalidScheduleError(j.Schedule.Display)
			}
			j.NextRunAt = next
		}
		j.Enabled = true
		j.State = "scheduled"
		j.PausedAt = nil
		j.PausedReason = nil
		return nil
	})
}

func (s *Store) Remove(ref string) (Job, error) {
	job, err := s.Resolve(ref)
	if err != nil {
		return Job{}, err
	}
	f, err := s.Load()
	if err != nil {
		return Job{}, err
	}
	out := make([]Job, 0, len(f.Jobs))
	for _, j := range f.Jobs {
		if j.ID != job.ID {
			out = append(out, j)
		}
	}
	f.Jobs = out
	if err := s.Save(f); err != nil {
		return Job{}, err
	}
	s.ClearNotepad(job.ID)
	return job, nil
}

func (s *Store) Due(now time.Time) ([]Job, error) {
	f, err := s.Load()
	if err != nil {
		return nil, err
	}
	var due []Job
	for _, j := range f.Jobs {
		if !IsRunnable(j) {
			continue
		}
		if IsDue(j, now) {
			due = append(due, j)
		}
	}
	return due, nil
}

func IsRunnable(j Job) bool {
	if !j.Enabled || j.State == "paused" || j.State == "disabled" || j.State == "completed" || j.State == "cancelled" {
		return false
	}
	return true
}

func IsDue(j Job, now time.Time) bool {
	stamp := JobNextRun(j)
	if stamp == "" {
		return false
	}
	t, err := parseISO(stamp, now.Location())
	if err != nil {
		return false
	}
	return !t.After(now)
}

func JobNextRun(j Job) string {
	switch v := j.NextRunAt.(type) {
	case string:
		return strings.TrimSpace(v)
	default:
		return ""
	}
}

func JobScript(j Job) string {
	s, _ := j.Script.(string)
	return strings.TrimSpace(s)
}

func JobWorkdir(j Job) string {
	s, _ := j.Workdir.(string)
	return strings.TrimSpace(s)
}

func JobTimezone(j Job) string {
	s, _ := j.Timezone.(string)
	return strings.TrimSpace(s)
}

func jobLocation(j Job, fallback *time.Location) *time.Location {
	if tz := JobTimezone(j); tz != "" {
		if z, err := time.LoadLocation(tz); err == nil {
			return z
		}
	}
	if fallback != nil {
		return fallback
	}
	return time.UTC
}

// ActiveProfileName matches official get_active_profile_name typography:
// last path component under profiles/, else "default".
func ActiveProfileName(hermesHome string) string {
	if hermesHome == "" {
		hermesHome = home.Dir()
	}
	norm := filepath.Clean(hermesHome)
	parent := filepath.Base(filepath.Dir(norm))
	if parent == "profiles" {
		return filepath.Base(norm)
	}
	return "default"
}
