package tools

import (
	"fmt"
	"strings"
)

const (
	clarifyUnavailable    = "Clarify tool is not available in this execution context."
	clarifyShape          = "Send questions=[{question, choices?, multi_select?}]."
	maxClarifyQuestions   = 5
	maxClarifyChoices     = 4
	maxClarifyChoiceChars = 120
)

// ClarifyReply is what Env.Clarify returns after presenting questions.
type ClarifyReply struct {
	Answers map[string]any
	Outcome string
	Notice  string
}

// ClarifyCallback presents questions to the user (CLI/TUI/gateway inject).
type ClarifyCallback func(questions []map[string]any) (ClarifyReply, error)

// Clarify asks 1–5 questions via env.Clarify (official clarify_tool).
func Clarify(args map[string]any, env Env) string {
	normalized, errMsg := normalizeClarifyQuestions(args["questions"])
	if errMsg != "" {
		return officialJSON(map[string]any{"error": errMsg})
	}
	if env.Clarify == nil {
		return officialJSON(map[string]any{"error": clarifyUnavailable})
	}
	reply, err := env.Clarify(normalized)
	if err != nil {
		return officialJSON(map[string]any{"error": fmt.Sprintf("Failed to get user input: %v", err)})
	}
	answers := reply.Answers
	if answers == nil {
		answers = map[string]any{}
	}
	var responses []any
	for _, q := range normalized {
		qid, _ := q["qid"].(string)
		multi, _ := q["multi_select"].(bool)
		status, value := clarifyResponseStatus(qid, answers, multi)
		responses = append(responses, map[string]any{
			"question":        q["question"],
			"choices_offered": q["choices_offered"],
			"status":          status,
			"user_response":   value,
		})
	}
	out := map[string]any{"responses": responses, "outcome": reply.Outcome}
	if reply.Notice != "" {
		out["notice"] = reply.Notice
	}
	return officialJSON(out)
}

func normalizeClarifyQuestions(raw any) ([]map[string]any, string) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, "questions must be a non-empty array. " + clarifyShape
	}
	if len(list) > maxClarifyQuestions {
		return nil, fmt.Sprintf("questions supports at most %d items.", maxClarifyQuestions)
	}
	var normalized []map[string]any
	for i, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("questions[%d] must be an object. %s", i, clarifyShape)
		}
		text := strings.TrimSpace(argString(m, "question", ""))
		if text == "" {
			return nil, fmt.Sprintf("questions[%d].question must be non-empty text.", i)
		}
		var choicesOffered []string
		if craw, has := m["choices"]; has && craw != nil {
			carr, ok := craw.([]any)
			if !ok {
				return nil, fmt.Sprintf("questions[%d].choices must be a list of strings.", i)
			}
			for pos, c := range carr {
				cs, ok := c.(string)
				if !ok {
					return nil, fmt.Sprintf("questions[%d].choices must be a list of strings.", i)
				}
				if len(strings.TrimSpace(cs)) > maxClarifyChoiceChars {
					return nil, fmt.Sprintf("questions[%d].choices[%d] is %d characters; the limit is %d. Move detail into the question text and resend.",
						i, pos, len(strings.TrimSpace(cs)), maxClarifyChoiceChars)
				}
				if s := strings.TrimSpace(cs); s != "" {
					choicesOffered = append(choicesOffered, s)
				}
			}
			if len(carr) > 0 && len(choicesOffered) == 0 {
				return nil, fmt.Sprintf("questions[%d].choices has %d entries but all are blank. Send real labels, or omit choices to ask open-ended.", i, len(carr))
			}
			if len(choicesOffered) > maxClarifyChoices {
				choicesOffered = choicesOffered[:maxClarifyChoices]
			}
		}
		multi := argBool(m, "multi_select", false) && len(choicesOffered) > 0
		entry := map[string]any{
			"qid": fmt.Sprintf("q%d", i), "question": text,
			"multi_select": multi,
		}
		if len(choicesOffered) > 0 {
			offered := append([]string(nil), choicesOffered...)
			entry["choices_offered"] = offered
			entry["choices"] = offered
		} else {
			entry["choices_offered"] = nil
			entry["choices"] = nil
		}
		normalized = append(normalized, entry)
	}
	return normalized, ""
}

func clarifyResponseStatus(qid string, answers map[string]any, multi bool) (string, any) {
	raw, has := answers[qid]
	if !has {
		return "unanswered", nil
	}
	if raw == nil || raw == "" {
		return "skipped", nil
	}
	cleaned := cleanClarifyAnswer(raw, multi)
	if cleaned == nil {
		return "skipped", nil
	}
	return "answered", cleaned
}

func cleanClarifyAnswer(raw any, multi bool) any {
	if multi {
		switch t := raw.(type) {
		case []any:
			var out []string
			for _, v := range t {
				if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
			if len(out) == 0 {
				return nil
			}
			return out
		case string:
			s := strings.TrimSpace(t)
			if s == "" {
				return nil
			}
			return []string{s}
		default:
			return nil
		}
	}
	if s, ok := raw.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return nil
		}
		return s
	}
	return fmt.Sprint(raw)
}
