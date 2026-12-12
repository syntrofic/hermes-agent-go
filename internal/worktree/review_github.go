package worktree

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/proc"
)

func runGH(dir string, env map[string]string, timeout time.Duration, args ...string) gitResult {
	child := maps.Clone(env)
	child["GH_PROMPT_DISABLED"] = "1"
	child["GH_NO_UPDATE_NOTIFIER"] = "1"
	child["GH_NO_EXTENSION_UPDATE_NOTIFIER"] = "1"
	r := proc.Run(context.Background(), proc.Cmd{Argv: append([]string{"gh"}, args...), Dir: dir, Env: proc.EnvList(child), Timeout: timeout, MaxOutput: 4 << 20})
	if r.Err != nil || r.TimedOut || r.Truncated {
		return gitResult{code: 1}
	}
	return gitResult{string(r.Stdout), string(r.Stderr), r.ExitCode}
}

func ProbeGH() map[string]bool {
	_, err := exec.LookPath("gh")
	ok := err == nil && runGH("", proc.NoninteractiveGitEnv(proc.BuildSubprocessEnv(nil, proc.BuildOptions{})), 10*time.Second, "auth", "status").ok()
	return map[string]bool{"available": err == nil, "authenticated": ok}
}
func (v *Review) gh(args ...string) gitResult {
	return runGH(v.repo.Root, v.env, 30*time.Second, args...)
}
func (v *Review) ShipInfo() reviewObject {
	ok := v.gh("auth", "status").ok()
	info := reviewObject{"ghReady": ok, "pr": nil}
	if ok {
		r := v.gh("pr", "view", "--json", "url,state,number")
		var pr reviewObject
		if r.ok() && json.Unmarshal([]byte(r.stdout), &pr) == nil && pr["url"] != nil && pr["url"] != "" {
			info["pr"] = reviewObject{"url": pr["url"], "number": pr["number"], "state": pr["state"]}
		}
	}
	return info
}
func (v *Review) CreatePR() (reviewObject, error) {
	_ = v.Push() // A remote branch may already exist.
	r := v.gh("pr", "create", "--fill")
	if !r.ok() {
		detail := []rune(strings.TrimSpace(r.stderr))
		if len(detail) == 0 {
			detail = []rune("is gh installed and authenticated?")
		}
		return nil, errors.New("gh pr create failed: " + string(detail[max(0, len(detail)-400):]))
	}
	lines := strings.Split(r.trim(), "\n")
	return reviewObject{"url": lines[len(lines)-1]}, nil
}

type remotePR struct {
	Number                         int
	State, Title, URL, HeadRefName string
	IsDraft, IsCrossRepository     bool
}
type remoteField struct {
	remotePR
	Nodes []remotePR
}

func uniquePRValues[T comparable](values []T) []T {
	seen := map[T]bool{}
	out := []T{}
	var empty T
	for _, val := range values {
		if val != empty && !seen[val] {
			out = append(out, val)
			seen[val] = true
			if len(out) == 300 {
				break
			}
		}
	}
	return out
}

func (v *Review) PRList(branches []string, numbers []int) reviewObject {
	branches = uniquePRValues(branches)
	numbers = uniquePRValues(numbers)
	prs := []reviewObject{}
	unavailable := reviewObject{"ghReady": false, "prs": prs}
	if len(branches)+len(numbers) == 0 {
		return unavailable
	}
	repo := v.gh("repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	owner, name, ok := strings.Cut(repo.trim(), "/")
	if !repo.ok() || !ok || owner == "" || name == "" {
		return unavailable
	}
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	const fields = "number state isDraft isCrossRepository title url headRefName"
	query := func(count int, byNumber bool) {
		for start := 0; start < count; start += 50 {
			var query strings.Builder
			fmt.Fprintf(&query, "query { repository(owner: %s, name: %s) {\n", q(owner), q(name))
			var keys []string
			for i := start; i < min(start+50, count); i++ {
				key := fmt.Sprintf("b%d", i-start)
				if byNumber {
					key = fmt.Sprintf("n%d", i-start)
					fmt.Fprintf(&query, "%s: pullRequest(number: %d) { %s }\n", key, numbers[i], fields)
				} else {
					fmt.Fprintf(&query, "%s: pullRequests(headRefName: %s, first: 5, orderBy: {field: CREATED_AT, direction: DESC}) { nodes { %s } }\n", key, q(branches[i]), fields)
				}
				keys = append(keys, key)
			}
			query.WriteString("} }")
			resp := v.gh("api", "graphql", "-f", "query="+query.String())
			var parsed struct {
				Data struct{ Repository map[string]remoteField }
			}
			if !resp.ok() || json.Unmarshal([]byte(resp.stdout), &parsed) != nil {
				continue
			}
			for _, key := range keys {
				field := parsed.Data.Repository[key]
				var pr remotePR
				if byNumber {
					pr = field.remotePR
				} else {
					for _, node := range field.Nodes {
						if !node.IsCrossRepository && node.HeadRefName != "" {
							pr = node
							break
						}
					}
				}
				if pr.HeadRefName != "" {
					prs = append(prs, reviewObject{"branch": pr.HeadRefName, "draft": pr.IsDraft, "number": pr.Number, "state": strings.ToLower(pr.State), "title": pr.Title, "url": pr.URL})
				}
			}
		}
	}
	query(len(branches), false)
	query(len(numbers), true)
	return reviewObject{"ghReady": true, "prs": prs}
}
