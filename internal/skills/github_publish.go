package skills

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// GitHubPublish runs official _github_publish: fork → branch → upload → open PR.
// Uses HERMES_GITHUB_API_BASE (default https://api.github.com) so tests can mock.
// Token from GITHUB_TOKEN / GH_TOKEN. Never logs the token.
func GitHubPublish(skillPath, skillName, targetRepo string) (ok bool, msg string) {
	targetRepo = strings.Trim(strings.TrimSpace(targetRepo), "/")
	if targetRepo == "" || !strings.Contains(targetRepo, "/") {
		return false, "invalid --repo (want owner/repo)"
	}
	tok := githubAuthToken()
	if tok == "" {
		return false, "GitHub authentication required"
	}
	base := githubAPIBase()
	headers := githubAuthHeaders()

	call := func(method, rel string, body any) (int, map[string]any, []byte, error) {
		var rdr io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return 0, nil, nil, err
			}
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, base+"/repos/"+rel, rdr)
		if err != nil {
			return 0, nil, nil, err
		}
		req.Header = headers.Clone()
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		cl := &http.Client{Timeout: 30 * time.Second}
		resp, err := cl.Do(req)
		if err != nil {
			return 0, nil, nil, err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		return resp.StatusCode, m, raw, nil
	}

	code, forkJSON, _, err := call(http.MethodPost, targetRepo+"/forks", nil)
	if err != nil {
		return false, fmt.Sprintf("Network error forking repo: %v", err)
	}
	var forkRepo string
	switch {
	case code == 200 || code == 202:
		forkRepo, _ = forkJSON["full_name"].(string)
		if forkRepo == "" {
			return false, fmt.Sprintf("Failed to fork %s: missing full_name", targetRepo)
		}
	case code == 403:
		return false, "GitHub token lacks permission to fork repos"
	default:
		return false, fmt.Sprintf("Failed to fork %s: %d", targetRepo, code)
	}

	defaultBranch := "main"
	if code, repoJSON, _, err := call(http.MethodGet, targetRepo, nil); err == nil && code == 200 {
		if b, _ := repoJSON["default_branch"].(string); b != "" {
			defaultBranch = b
		}
	}

	code, refJSON, _, err := call(http.MethodGet, forkRepo+"/git/refs/heads/"+defaultBranch, nil)
	if err != nil || code != 200 {
		return false, fmt.Sprintf("Failed to get base branch: %v", errOrStatus(err, code))
	}
	obj, _ := refJSON["object"].(map[string]any)
	baseSHA, _ := obj["sha"].(string)
	if baseSHA == "" {
		return false, "Failed to get base branch: missing sha"
	}

	branchName := "add-skill-" + skillName
	code, _, _, err = call(http.MethodPost, forkRepo+"/git/refs", map[string]any{
		"ref": "refs/heads/" + branchName, "sha": baseSHA,
	})
	if err != nil {
		return false, fmt.Sprintf("Failed to create branch: %v", err)
	}
	if code >= 300 && code != 422 { // 422 = branch may already exist
		return false, fmt.Sprintf("Failed to create branch: %d", code)
	}

	root := skillPath
	err = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		code, _, _, err := call(http.MethodPut, forkRepo+"/contents/skills/"+skillName+"/"+rel, map[string]any{
			"message": fmt.Sprintf("Add %s skill: %s", skillName, rel),
			"content": base64.StdEncoding.EncodeToString(b),
			"branch":  branchName,
		})
		if err != nil {
			return fmt.Errorf("Failed to upload %s: %v", rel, err)
		}
		if code >= 300 {
			return fmt.Errorf("Failed to upload %s: %d", rel, code)
		}
		return nil
	})
	if err != nil {
		return false, err.Error()
	}

	headOwner := strings.SplitN(forkRepo, "/", 2)[0]
	code, prJSON, raw, err := call(http.MethodPost, targetRepo+"/pulls", map[string]any{
		"title": "Add skill: " + skillName,
		"body": "Submitting the `" + skillName + "` skill via Hermes Skills Hub.\n\n" +
			"This skill was scanned by the Hermes Skills Guard before submission.",
		"head": headOwner + ":" + branchName,
		"base": defaultBranch,
	})
	if err != nil {
		return false, fmt.Sprintf("Network error creating PR: %v", err)
	}
	if code == 201 {
		html, _ := prJSON["html_url"].(string)
		return true, "PR created: " + html
	}
	snippet := string(raw)
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	return false, fmt.Sprintf("Failed to create PR: %d %s", code, snippet)
}

func errOrStatus(err error, code int) string {
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("status %d", code)
}
