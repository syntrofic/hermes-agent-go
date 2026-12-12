package store

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const (
	skillPrefix    = "[IMPORTANT: The user has invoked the "
	autoLoadPrefix = "[IMPORTANT: The \""
)

type SkillSession struct{ ID, Title, Content string }

// SkillSessions considers the first non-null user turn, including sessions
// where a system message or another kind of event came before that turn.
func (db *DB) SkillSessions(limit int) ([]SkillSession, error) {
	if limit == 0 {
		limit = 200
	}
	rows, err := db.SQL.Query(`SELECT s.id,s.title,m.content FROM sessions s JOIN messages m ON m.id=(
        SELECT m2.id FROM messages m2 WHERE m2.session_id=s.id AND m2.role='user' AND m2.content IS NOT NULL
        ORDER BY m2.timestamp,m2.id LIMIT 1)
        WHERE s.title IS NOT NULL AND (m.content LIKE ? OR m.content LIKE ?)
        ORDER BY s.started_at DESC LIMIT ?`, skillPrefix+"%", autoLoadPrefix+"%", max(1, limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []SkillSession
	for rows.Next() {
		var s SkillSession
		if err = rows.Scan(&s.ID, &s.Title, &s.Content); err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

// SkillDescription extracts only the request typed after skill scaffolding.
// Never fall back to the full payload when sending an auxiliary title request.
func SkillDescription(content string) string {
	fields := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if rest, ok := strings.CutPrefix(content, autoLoadPrefix); ok {
		name, _, found := strings.Cut(rest, "\"")
		const footer = "then run them with the terminal tool using the absolute path."
		if i := strings.LastIndex(content, footer); i >= 0 {
			tail := strings.TrimSpace(content[i+len(footer):])
			suffixes := [][2]string{{"[Skill config (", "\n]"}, {"[Skill setup note: ", "]\n\n"}, {"[This skill has supporting files", "/scripts/foo.js`)."}}
			for tail != "" {
				skip := false
				for _, pair := range suffixes {
					if strings.HasPrefix(tail, pair[0]) {
						_, after, _ := strings.Cut(tail, pair[1])
						tail = strings.TrimSpace(after)
						skip = true
						break
					}
				}
				if !skip {
					return fields(tail)
				}
			}
		}
		if found && name != "" {
			return "/" + name
		}
		return ""
	}
	if !strings.HasPrefix(content, skillPrefix) {
		return ""
	}
	label := ""
	if rest, ok := strings.CutPrefix(content, skillPrefix+"\""); ok {
		name, _, found := strings.Cut(rest, "\"")
		if found {
			label = strings.TrimSpace(name)
			if label != "" && !strings.HasPrefix(label, "/") {
				label = "/" + label
			}
		}
	}
	var instruction string
	if strings.Contains(content, " skill bundle,") {
		_, after, _ := strings.Cut(content, "\nUser instruction: ")
		instruction, _, _ = strings.Cut(after, "\n\n[Loaded as part of the ")
	} else if strings.Contains(content, "The full skill content is loaded below.]") {
		const marker = "The user has provided the following instruction alongside the skill invocation: "
		if i := strings.LastIndex(content, marker); i >= 0 {
			instruction, _, _ = strings.Cut(content[i+len(marker):], "\n\n[Runtime note:")
		}
	}
	instruction, _, _ = strings.Cut(instruction, "\x1e")
	instruction = fields(instruction)
	if instruction == "" {
		return label
	}
	if label == "" {
		return instruction
	}
	return label + " — " + instruction
}

var titleLineage = regexp.MustCompile(`^(.*?) #([0-9]+)$`)

func (db *DB) NextTitleInLineage(base string) (string, error) {
	if match := titleLineage.FindStringSubmatch(base); match != nil {
		base = match[1]
	}
	rows, err := db.SQL.Query(`SELECT title FROM sessions WHERE title=? OR title LIKE ? ESCAPE '\'`, base, escapeLike(base)+" #%")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	highest := 0
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return "", err
		}
		highest = max(highest, 1)
		if m := titleLineage.FindStringSubmatch(title); m != nil {
			if n, e := strconv.Atoi(m[2]); e == nil {
				highest = max(highest, n)
			}
		}
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	if highest == 0 {
		return base, nil
	}
	return fmt.Sprintf("%s #%d", base, highest+1), nil
}
