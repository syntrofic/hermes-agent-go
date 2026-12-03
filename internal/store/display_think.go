package store

import (
	"regexp"
	"strings"
)

// Official THINK_TAG_NAMES and _TOOL_CALL_TAG_NAMES (agent.think_scrubber /
// agent.agent_runtime_helpers).
const thinkTagAlt = `think|thinking|reasoning|thought|REASONING_SCRATCHPAD|思考|反思|推理|推敲|mm:think`
const toolCallTagAlt = `tool_call|tool_calls|tool_result|function_call|function_calls|toolcall`
const toolCallNSPrefix = `(?:[\w.-]+:)?`

var (
	closedReasoningRe          = regexp.MustCompile(`(?is)<(?:` + thinkTagAlt + `)>.*?</(?:` + thinkTagAlt + `)>`)
	closedToolCallRe           = regexp.MustCompile(`(?is)<` + toolCallNSPrefix + `(?:` + toolCallTagAlt + `)\b[^>]*>.*?</` + toolCallNSPrefix + `(?:` + toolCallTagAlt + `)>`)
	functionNameOpenRe         = regexp.MustCompile(`(?i)^<function\b[^>]*\bname\s*=[^>]*>`)
	unterminatedReasoningRe    = regexp.MustCompile(`(?is)(?:^|\n)[ \t]*<(?:` + thinkTagAlt + `)\b[^>]*>.*$`)
	orphanReasoningRe          = regexp.MustCompile(`(?i)</?(?:` + thinkTagAlt + `)>\s*`)
	strayToolCallCloserRe      = regexp.MustCompile(`(?i)</(?:` + toolCallNSPrefix + `(?:` + toolCallTagAlt + `|function))>\s*`)
	unterminatedToolCallOpenRe = regexp.MustCompile(`(?is)(?:^|\n)[ \t]*<` + toolCallNSPrefix + `(?:` + toolCallTagAlt + `)\b[^>]*>.*$`)
	argTagLineRe               = regexp.MustCompile(`(?im)(?:^|\n)[ \t]*[\w.:-]*</?arg_(?:key|value)\b[^\n]*`)
	argTagCloserLineRe         = regexp.MustCompile(`(?im)(?:^|\n)[^\n<]*</arg_(?:key|value)>[ \t\r]*$`)
)

// stripThinkBlocks is official strip_think_blocks: closed reasoning and
// tool-call XML, named <function name=...> blocks, unterminated open tags at a
// block boundary, orphan tags, stray closers, and unclosed tool-call / arg
// fragment lines.
func stripThinkBlocks(content string) string {
	if content == "" {
		return content
	}
	content = closedReasoningRe.ReplaceAllString(content, "")
	content = closedToolCallRe.ReplaceAllString(content, "")
	content = stripNamedFunctionBlocks(content)
	content = unterminatedReasoningRe.ReplaceAllString(content, "")
	content = orphanReasoningRe.ReplaceAllString(content, "")
	content = strayToolCallCloserRe.ReplaceAllString(content, "")
	content = unterminatedToolCallOpenRe.ReplaceAllString(content, "")
	content = argTagLineRe.ReplaceAllString(content, "")
	content = argTagCloserLineRe.ReplaceAllString(content, "")
	return content
}

func stripNamedFunctionBlocks(s string) string {
	var b strings.Builder
	i := 0
	for i < len(s) {
		idx := indexFold(s, "<function", i)
		if idx < 0 {
			b.WriteString(s[i:])
			break
		}
		j := idx
		for j > 0 && (s[j-1] == ' ' || s[j-1] == '\t') {
			j--
		}
		atBoundary := j == 0 || strings.ContainsRune("\n\r.!?:", rune(s[j-1]))
		gt := strings.IndexByte(s[idx:], '>')
		if !atBoundary || gt < 0 || !functionNameOpenRe.MatchString(s[idx:idx+gt+1]) {
			b.WriteString(s[i : idx+1])
			i = idx + 1
			continue
		}
		restStart := idx + gt + 1
		closeAt := indexFold(s, "</function>", restStart)
		if closeAt < 0 {
			b.WriteString(s[i : idx+1])
			i = idx + 1
			continue
		}
		b.WriteString(s[i:j])
		i = closeAt + len("</function>")
	}
	return b.String()
}

func indexFold(s, sub string, start int) int {
	if start > len(s) {
		return -1
	}
	lower := strings.ToLower(s[start:])
	at := strings.Index(lower, strings.ToLower(sub))
	if at < 0 {
		return -1
	}
	return start + at
}
