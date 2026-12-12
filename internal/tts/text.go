package tts

import (
	"html"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The synthesis pipeline is independent of the backend. In particular it
// runs before chunking so a reasoning block cannot leak across a boundary.
type replacement struct {
	pattern *regexp.Regexp
	text    string
}

func substitutions(pairs ...string) []replacement {
	var result []replacement
	for i := 0; i < len(pairs); i += 2 {
		result = append(result, replacement{regexp.MustCompile(pairs[i]), pairs[i+1]})
	}
	return result
}

func replaceAll(s string, rules []replacement) string {
	for _, r := range rules {
		s = r.pattern.ReplaceAllString(s, r.text)
	}
	return s
}

var nonspoken = substitutions(
	`(?is)<think[\s>].*?</think>`, " ",
	`(?is)<think[\s>].*$`, " ",
	`(?m)^\s*⚠️?\s*File-mutation verifier:.*(?:\n[ \t]+•.*)*`, " ",
)
var markdown = substitutions(
	"(?s)```.*?```", " ",
	`!\[([^\]]*)\]\((?:[^()]|\([^)]*\))*\)`, " $1 ",
	`\[([^\]]+)\]\((?:[^()]|\([^)]*\))*\)`, "$1",
	`https?://\S+`, "",
	`MEDIA:\S+`, " ",
	"`([^`]+)`", "$1",
	`(?s)\*\*(.+?)\*\*`, "$1",
	`(?s)__(.+?)__`, "$1",
	`(?s)\*([^*]+?)\*`, "$1",
	`(?s)_([^_]+?)_`, "$1",
	`(?s)~~(.+?)~~`, "$1",
	`(?m)^[ \t]{0,3}#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$`, "$1\x00",
	`(?m)^\s*>\s?`, "",
	`(?m)^\s*(?:[-*+]|\d+[.)])\s+`, "",
	`(?m)^\s*[-*_]{3,}\s*$`, "",
	`\s*\|\s*`, "; ",
)

var temperature = func() []replacement {
	var out []replacement
	const number = `([-+]?\d+(?:\.\d+)?)`
	for _, unit := range []struct{ name, word string }{{"C", "Celsius"}, {"F", "Fahrenheit"}} {
		end := `\s*°\s*` + unit.name + `\b`
		out = append(out, substitutions(
			`(?i)(^|\W)`+number+`\s*[–—-]\s*`+number+end, "$1$2 to $3 degrees "+unit.word,
			`(?i)(^|\W)`+number+end, "$1$2 degrees "+unit.word,
			`(?i)°\s*`+unit.name+`\b`, "degrees "+unit.word,
		)...)
	}
	return out
}()

var symbols = substitutions(
	`(\d)\s*°`, "$1 degrees", "°", " degrees",
	`(?i)(\d)\s*km\s*/\s*h\b`, "$1 kilometres per hour",
	`(?i)(\d)\s*mm\b`, "$1 millimetres",
	`(?i)(\d)\s*cm\b`, "$1 centimetres",
	`(?i)(\d)\s*m\b`, "$1 metres",
	`(\d)\s*/\s*([a-zA-Z])`, "$1 per $2",
	`(?i)NZ\$\s*([\d,]*\d(?:\.\d+)?)`, "$1 New Zealand dollars",
	`(?i)A\$\s*([\d,]*\d(?:\.\d+)?)`, "$1 Australian dollars",
	`(?i)US\$\s*([\d,]*\d(?:\.\d+)?)`, "$1 US dollars",
	`€\s*([\d,]*\d(?:\.\d+)?)`, "$1 euros",
	`£\s*([\d,]*\d(?:\.\d+)?)`, "$1 pounds",
	`\$\s*([\d,]*\d(?:\.\d+)?)`, "$1 dollars",
	`(\d)\s*%`, "$1 percent",
	`[•◦▪▫]`, " ", "&", " and ", `[→⇒]`, " to ", `[≈~]`, " about ",
	`[\x{1F1E6}-\x{1F1FF}\x{1F300}-\x{1F64F}\x{1F680}-\x{1FAFF}☀-➿\x{FE0E}\x{FE0F}]+`, "",
	`(?i)\b(?:sha(?:-?256|-?512|-?1|3)?|blake2[ab]?|md5|crc32?)[:\s]+[0-9a-f]{7,64}`, " ",
)
var (
	identifier = regexp.MustCompile(`[a-zA-Z0-9_./~@-]+`)
	dateToken  = regexp.MustCompile(`^\d{4}[-/]\d{1,2}(?:[-/]\d{1,2})?$`)
	hexToken   = regexp.MustCompile(`(?i)^[a-f0-9]{7,64}$`)
	fileToken  = regexp.MustCompile(`(?i)\.(?:wav|ogg|mp3|flac|m4a|aac|py|pyc|ts|tsx|js|jsx|mjs|cjs|json|yaml|yml|toml|md|mdx|txt|csv|xlsx|xls|pdf|png|jpg|jpeg|gif|webp|svg|log|sql|sh|bash|zsh|rs|go|java|rb|php|html|css|lock|tar|gz|zip|db|sqlite|sqlite3|onnx|pt|bin|env|ini|conf|cfg|xml)\b`)
	uuidToken  = regexp.MustCompile(`(?i)[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}`)
)

func readableToken(token string) string {
	if strings.Contains(token, "@") || dateToken.MatchString(token) {
		return token
	}
	if strings.HasPrefix(token, "/") || strings.HasPrefix(token, "~/") || strings.HasPrefix(token, "./") || strings.HasPrefix(token, "../") || fileToken.MatchString(token) || uuidToken.MatchString(token) {
		return " "
	}
	if !strings.ContainsAny(token, "0123456789") {
		return token
	}
	sep := 0
	for _, r := range "_./" {
		if strings.ContainsRune(token, r) {
			sep++
		}
	}
	hyphens := strings.Count(token, "-")
	if hexToken.MatchString(token) || strings.Contains(token, "/") || sep >= 2 || hyphens >= 2 || hyphens > 0 && sep > 0 {
		return " "
	}
	return token
}

var sentencePauses = substitutions(
	`[ \t]{2,}`, " ",
	`\s+([,.;:!?])`, "$1",
	`(^|[^a-zA-Z0-9])([,.;:!?])([a-zA-Z])`, "$1$2 $3",
	`\.{4,}`, "...",
	`([^0-9])(?:[:;]\s*)+$`, "$1.",
	`\n{2,}`, ". ",
	`([.!?;:,])\n`, "$1 ",
	"\n", ". ",
	`\.\s*\.`, ".",
	`[ \t]{2,}`, " ",
)

func spokenParagraphs(s string) string {
	raw := strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
	count := 0
	for _, line := range raw {
		if strings.TrimSpace(strings.ReplaceAll(line, "\x00", "")) != "" {
			count++
		}
	}
	var lines []string
	pending := ""
	flush := func() {
		if pending != "" {
			lines = append(lines, pending+".")
			pending = ""
		}
	}
	for _, v := range raw {
		line := strings.TrimSpace(strings.ReplaceAll(v, "\x00", ""))
		if line == "" {
			if pending == "" && len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			continue
		}
		if strings.HasSuffix(strings.TrimSpace(v), "\x00") {
			flush()
			pending = strings.TrimRight(line, ".:;,")
			continue
		}
		if pending != "" {
			line = pending + ", " + line
			pending = ""
		}
		if count > 1 {
			switch line[len(line)-1] {
			case ':', ';':
				line = strings.TrimSpace(strings.TrimRight(line, ":;")) + "."
			case '.', '!', '?':
			default:
				line += "."
			}
		}
		lines = append(lines, line)
	}
	flush()
	return strings.TrimSpace(replaceAll(strings.Join(lines, "\n"), sentencePauses))
}

var normalizedSymbols = strings.NewReplacer("\u00a0", " ", "\u2007", " ", "\u202f", " ", "−", "-", "…", "...")

func PrepareSpokenText(text string) string {
	s := html.UnescapeString(replaceAll(text, nonspoken))
	s = normalizedSymbols.Replace(replaceAll(s, markdown))
	s = replaceAll(replaceAll(s, temperature), symbols)
	return spokenParagraphs(identifier.ReplaceAllStringFunc(s, readableToken))
}

// SplitText mirrors speech/synthesis/delivery.py. Count code points, preserve
// complete sentences where possible, then fall back to words and hard slices.
func SplitText(text string, limit int) []string {
	if limit <= 0 {
		limit = 4000
	}
	words := strings.FieldsFunc(text, unicode.IsSpace)
	sentences := []string{}
	start := 0
	for i, w := range words {
		if i+1 < len(words) && !strings.ContainsAny(w[len(w)-1:], ".!?;:,") {
			continue
		}
		chunk := words[start : i+1]
		start = i + 1
		sentence := strings.Join(chunk, " ")
		if utf8.RuneCountInString(sentence) <= limit {
			sentences = append(sentences, sentence)
			continue
		}
		sentences = append(sentences, packWords(chunk, limit, true)...)
	}
	return packWords(sentences, limit, false)
}

func packWords(words []string, limit int, cut bool) []string {
	chunks := []string{}
	var buf strings.Builder
	current := 0
	flush := func() {
		if current > 0 {
			chunks = append(chunks, buf.String())
			buf.Reset()
			current = 0
		}
	}
	for _, piece := range words {
		n := utf8.RuneCountInString(piece)
		if current > 0 && current+1+n > limit {
			flush()
		}
		if cut && n > limit {
			chars := []rune(piece)
			for i := 0; i < n; i += limit {
				chunks = append(chunks, string(chars[i:min(n, i+limit)]))
			}
			continue
		}
		if current != 0 {
			buf.WriteByte(' ')
			current++
		}
		buf.WriteString(piece)
		current += n
	}
	flush()
	return chunks
}
