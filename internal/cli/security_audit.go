package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
)

func init() {
	Register("security", cmdSecurityAudit)
	Register("security audit", cmdSecurityAudit)
}

var osvEndpoint = "https://api.osv.dev/v1"
var advisoryTiers = map[string]int{"UNKNOWN": 0, "LOW": 1, "MODERATE": 2, "MEDIUM": 2, "HIGH": 3, "CRITICAL": 4}

type advisory struct {
	ID       string   `json:"vuln_id"`
	Severity string   `json:"severity"`
	Summary  string   `json:"summary"`
	Fixed    []string `json:"fixed_versions"`
}
type securityFinding struct {
	inventoryItem
	advisory
}
type advisoryReport struct {
	Scanned  int               `json:"total_components_scanned"`
	Count    int               `json:"finding_count"`
	Findings []securityFinding `json:"findings"`
}

func osvRequest(client *http.Client, route string, payload, result any) error {
	var data io.Reader
	method := "GET"
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		method = "POST"
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, osvEndpoint+route, data)
	if err != nil {
		return errors.New("invalid advisory service URL")
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("advisory service unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP Error %d: %s", resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20+1))
	if err != nil || len(raw) > 16<<20 || json.Unmarshal(raw, result) != nil {
		return errors.New("invalid advisory service response")
	}
	return nil
}

func osvDetail(client *http.Client, id string) advisory {
	type severity struct{ Severity string }
	var row struct {
		Summary  string
		Database severity `json:"database_specific"`
		Affected []struct {
			Ecosystem severity `json:"ecosystem_specific"`
			Ranges    []struct{ Events []struct{ Fixed string } }
		}
	}
	out := advisory{ID: id, Severity: "UNKNOWN", Fixed: []string{}}
	if id == "." || id == ".." || osvRequest(client, "/vulns/"+url.PathEscape(id), nil, &row) != nil {
		return out
	}
	out.Summary = strings.TrimSpace(row.Summary)
	levels := []string{row.Database.Severity}
	seen := map[string]bool{}
	for _, component := range row.Affected {
		levels = append(levels, component.Ecosystem.Severity)
		for _, r := range component.Ranges {
			for _, event := range r.Events {
				if event.Fixed != "" && !seen[event.Fixed] {
					out.Fixed = append(out.Fixed, event.Fixed)
					seen[event.Fixed] = true
				}
			}
		}
	}
	for _, level := range levels {
		if value := strings.ToUpper(strings.TrimSpace(level)); value != "" {
			if _, ok := advisoryTiers[value]; ok {
				out.Severity = value
				break
			}
		}
	}
	return out
}

func securityAdvisories(items []inventoryItem) ([]securityFinding, error) {
	client := authGrantClient()
	ids := map[inventoryItem][]string{}
	details := map[string]advisory{}
	var unique []string
	for batch := range slices.Chunk(items, 1000) {
		queries := make([]any, 0, len(batch))
		for _, v := range batch {
			// Never send a local path, plugin name or server configuration.
			queries = append(queries, map[string]any{"package": map[string]string{"name": v.Package, "ecosystem": v.Ecosystem}, "version": v.Version})
		}
		var result struct {
			Results []struct{ Vulns []struct{ ID string } }
		}
		if err := osvRequest(client, "/querybatch", map[string]any{"queries": queries}, &result); err != nil {
			return nil, err
		}
		if len(result.Results) != len(batch) {
			return nil, errors.New("incomplete advisory service response")
		}
		for i, record := range result.Results {
			var matches []string
			for _, entry := range record.Vulns {
				if entry.ID == "" {
					continue
				}
				matches = append(matches, entry.ID)
				if _, ok := details[entry.ID]; !ok {
					details[entry.ID] = advisory{}
					unique = append(unique, entry.ID)
				}
			}
			if len(matches) > 0 {
				ids[batch[i]] = matches
			}
		}
	}
	// Only public advisory IDs need a second request. A failed detail read
	// leaves that item in the report with the upstream UNKNOWN severity.
	var wg sync.WaitGroup
	var mu sync.Mutex
	work := make(chan string)
	for range min(8, len(unique)) {
		wg.Go(func() {
			for id := range work {
				detail := osvDetail(client, id)
				mu.Lock()
				details[id] = detail
				mu.Unlock()
			}
		})
	}
	for _, id := range unique {
		work <- id
	}
	close(work)
	wg.Wait()
	findings := []securityFinding{}
	for _, item := range items {
		for _, id := range ids[item] {
			findings = append(findings, securityFinding{item, details[id]})
		}
		delete(ids, item)
	}
	slices.SortStableFunc(findings, func(a, b securityFinding) int {
		return cmp.Or(cmp.Compare(advisoryTiers[b.Severity], advisoryTiers[a.Severity]), strings.Compare(a.Source, b.Source), strings.Compare(strings.ToLower(a.Package), strings.ToLower(b.Package)), strings.Compare(a.ID, b.ID))
	})
	return findings, nil
}

func cmdSecurityAudit(c *Ctx) int {
	total := securityInventory(c)
	js := boolArg(c, "json")
	if len(total) == 0 {
		if js {
			fmt.Fprintln(c.Stdout, `{"total_components_scanned": 0, "finding_count": 0, "findings": []}`)
		} else {
			fmt.Fprintln(c.Stdout, "No components discovered (everything skipped, or empty environment).")
		}
		return 0
	}
	findings, err := securityAdvisories(total)
	if err != nil {
		fmt.Fprintln(c.Stderr, "audit failed: OSV batch query failed:", err)
		return 2
	}
	if js {
		var out bytes.Buffer
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(advisoryReport{len(total), len(findings), findings})
		fmt.Fprint(c.Stdout, asciiEscape(out.String()))
	} else if len(findings) == 0 {
		fmt.Fprintf(c.Stdout, "No known vulnerabilities found across %d component(s).\n", len(total))
	} else {
		fmt.Fprintf(c.Stdout, "Found %d known vulnerability finding(s) across %d component(s):\n\n", len(findings), len(total))
		last := ""
		for _, f := range findings {
			if f.Source != last {
				fmt.Fprintf(c.Stdout, "[%s]\n", peerDisplay(f.Source))
				last = f.Source
			}
			fmt.Fprintf(c.Stdout, "  %-8s  %s==%s  %s\n", f.Severity, f.Package, f.Version, peerDisplay(f.ID))
			if f.Summary != "" {
				summary := []rune(f.Summary)
				if len(summary) > 100 {
					summary = append(summary[:97], '.', '.', '.')
				}
				fmt.Fprintf(c.Stdout, "           %s\n", peerDisplay(string(summary)))
			}
			if len(f.Fixed) > 0 {
				fmt.Fprintf(c.Stdout, "           fixed in: %s\n", peerDisplay(strings.Join(f.Fixed[:min(3, len(f.Fixed))], ", ")))
			}
		}
	}
	tier := strings.ToUpper(cmp.Or(strArg(c, "fail_on"), "critical"))
	if len(findings) > 0 && advisoryTiers[findings[0].Severity] >= advisoryTiers[tier] {
		return 1
	}
	return 0
}
