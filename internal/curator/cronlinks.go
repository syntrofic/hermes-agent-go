package curator

// Curator-side reads/writes of cron/jobs.json skill links (official cron.jobs
// referenced_skill_names / rewrite_skill_refs and agent.curator_backup._restore_cron_skill_links).
// Only the skills/skill fields are touched; every other job field round-trips untouched.

import (
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

func cronJobsFile() string { return filepath.Join(home.Dir(), "cron", "jobs.json") }

// jobsList is curator_backup._jobs_list: {"jobs": [...]} or a bare list.
func jobsList(v any) ([]any, bool) {
	if mp, ok := v.(*pyval.Map); ok {
		v = mget(mp, "jobs")
	}
	arr, ok := v.([]any)
	return arr, ok
}

func loadJobsRaw() ([]any, error) {
	b, err := os.ReadFile(cronJobsFile())
	if os.IsNotExist(err) {
		return []any{}, nil
	}
	if err != nil {
		return nil, err
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "\ufffd")
	}
	v, err := pyval.FromJSON([]byte(text))
	if err != nil {
		return nil, err
	}
	jobs, ok := jobsList(v)
	if !ok {
		return []any{}, nil
	}
	return jobs, nil
}

func saveJobsRaw(jobs []any) error {
	dir := filepath.Dir(cronJobsFile())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	body := dumpJSON(m("jobs", jobs, "updated_at", isoformat(time.Now())), 2, false, false)
	return atomicWrite(cronJobsFile(), []byte(body), ".jobs_", 0o600, true)
}

func withJobsLock(fn func() error) error {
	unlock, err := fileLock(filepath.Join(home.Dir(), "cron", ".jobs.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// normalizeSkillList is cron.jobs._normalize_skill_list.
func normalizeSkillList(skill, skills any) []string {
	var raw []any
	switch x := skills.(type) {
	case nil:
		if truthy(skill) {
			raw = []any{skill}
		}
	case string:
		raw = []any{x}
	case []any:
		raw = x
	default:
		raw = []any{x}
	}
	var out []string
	for _, it := range raw {
		text := ""
		if truthy(it) {
			text = strings.TrimSpace(pyval.Str(it))
		}
		if text != "" && indexOf(out, text) < 0 {
			out = append(out, text)
		}
	}
	return out
}

// canonicalSkillRef is cron.jobs._canonical_skill_ref (absolute paths under a trusted root →
// relative lookup name).
func canonicalSkillRef(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	if filepath.IsAbs(v) {
		for _, root := range append([]string{skillsDir()}, externalOwnedRoots()...) {
			if rel, ok := relPosix(resolvePath(v), resolvePath(root)); ok && rel != "." {
				v = rel
				break
			}
		}
	}
	return strings.TrimLeft(strings.TrimSpace(v), "/")
}

// cronReferencedSkills is cron.jobs.referenced_skill_names (empty on a corrupt store).
func cronReferencedSkills() set {
	jobs, err := loadJobsRaw()
	out := set{}
	if err != nil {
		return out
	}
	for _, j := range jobs {
		job, ok := j.(*pyval.Map)
		if !ok {
			continue
		}
		for _, n := range normalizeSkillList(mget(job, "skill"), mget(job, "skills")) {
			if c := canonicalSkillRef(n); c != "" {
				out[c] = true
			}
		}
	}
	return out
}

// rewriteSkillRefs is cron.jobs.rewrite_skill_refs.
func rewriteSkillRefs(consolidated map[string]string, consolidatedOrder []string, pruned []string) (*pyval.Map, error) {
	prunedSet := set{}
	for _, p := range pruned {
		if _, ok := consolidated[p]; !ok {
			prunedSet[p] = true
		}
	}
	if len(consolidated) == 0 && len(prunedSet) == 0 {
		return m("rewrites", []any{}, "jobs_updated", int64(0), "jobs_scanned", int64(0)), nil
	}
	var result *pyval.Map
	err := withJobsLock(func() error {
		jobs, err := loadJobsRaw()
		if err != nil {
			return err
		}
		rewrites := []any{}
		for _, j := range jobs {
			job, ok := j.(*pyval.Map)
			if !ok {
				continue
			}
			before := normalizeSkillList(mget(job, "skill"), mget(job, "skills"))
			if len(before) == 0 {
				continue
			}
			mapped := pyval.NewMap()
			dropped := []any{}
			var next []string
			for _, name := range before {
				if target, ok := consolidated[name]; ok {
					mapped.Set(name, target)
					if target != "" && indexOf(next, target) < 0 {
						next = append(next, target)
					}
				} else if prunedSet[name] {
					dropped = append(dropped, name)
				} else if indexOf(next, name) < 0 {
					next = append(next, name)
				}
			}
			if strings.Join(next, "\x00") == strings.Join(before, "\x00") {
				continue
			}
			nextAny := make([]any, len(next))
			for i, s := range next {
				nextAny[i] = s
			}
			job.Set("skills", nextAny)
			if len(next) > 0 {
				job.Set("skill", next[0])
			} else {
				job.Set("skill", nil)
			}
			beforeAny := make([]any, len(before))
			for i, s := range before {
				beforeAny[i] = s
			}
			rewrites = append(rewrites, m("job_id", mget(job, "id"), "job_name", strOr(mget(job, "name"), pyval.Str(orEmpty(mget(job, "id")))),
				"before", beforeAny, "after", nextAny, "mapped", mapped, "dropped", dropped))
		}
		if len(rewrites) > 0 {
			if err := saveJobsRaw(jobs); err != nil {
				return err
			}
		}
		result = m("rewrites", rewrites, "jobs_updated", int64(len(rewrites)), "jobs_scanned", int64(len(jobs)))
		return nil
	})
	_ = consolidatedOrder
	return result, err
}
