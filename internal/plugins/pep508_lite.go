package plugins

import (
	"fmt"
	"strings"
	"unicode"
)

// Minimal PEP 508 subset for validate: name + optional extras/version/markers,
// and direct-reference URL (`name @ url`). Not a full packaging.requirements port.

type pep508Req struct {
	name string
	url  string
}

func canonicalizePyName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r == '_' || r == '.' || r == '-' {
			b.WriteByte('-')
		} else {
			b.WriteRune(r)
		}
	}
	// collapse repeated -
	s := b.String()
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return s
}

func parsePEP508(spec string) (pep508Req, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return pep508Req{}, fmt.Errorf("invalid requirement: empty")
	}
	// Strip environment marker (`; ...`) for name/url parse — markers stay unvalidated.
	base := spec
	if i := strings.IndexByte(spec, ';'); i >= 0 {
		base = strings.TrimSpace(spec[:i])
	}
	if base == "" {
		return pep508Req{}, fmt.Errorf("invalid requirement: %q", spec)
	}
	// Direct URL reference: name[@extras]? @ url
	if at := indexDirectAt(base); at >= 0 {
		left := strings.TrimSpace(base[:at])
		url := strings.TrimSpace(base[at+1:])
		name, err := pep508Name(left)
		if err != nil {
			return pep508Req{}, fmt.Errorf("invalid requirement: %q", spec)
		}
		if url == "" {
			return pep508Req{}, fmt.Errorf("invalid requirement: %q", spec)
		}
		return pep508Req{name: name, url: url}, nil
	}
	name, err := pep508Name(base)
	if err != nil {
		return pep508Req{}, fmt.Errorf("invalid requirement: %q", spec)
	}
	return pep508Req{name: name}, nil
}

// indexDirectAt finds the PEP 508 direct-reference `@` (not inside extras `[...]`).
func indexDirectAt(s string) int {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case '@':
			if depth == 0 {
				// require whitespace or start/end style: packaging allows `name@url` and `name @ url`
				return i
			}
		}
	}
	return -1
}

func pep508Name(left string) (string, error) {
	left = strings.TrimSpace(left)
	if left == "" {
		return "", fmt.Errorf("missing name")
	}
	// Name is longest valid PEP 508 name prefix.
	end := 0
	for i, r := range left {
		ok := unicode.IsLetter(r) || unicode.IsDigit(r) || (i > 0 && (r == '.' || r == '_' || r == '-'))
		if !ok {
			break
		}
		end = i + len(string(r))
	}
	namePart := strings.TrimSpace(left[:end])
	if !validPEP508Name(namePart) {
		return "", fmt.Errorf("bad name %q", namePart)
	}
	rest := strings.TrimSpace(left[end:])
	if err := validatePEP508Rest(rest); err != nil {
		return "", err
	}
	return namePart, nil
}

func validatePEP508Rest(rest string) error {
	if rest == "" {
		return nil
	}
	if rest[0] == '[' {
		close := strings.IndexByte(rest, ']')
		if close < 0 {
			return fmt.Errorf("invalid extras")
		}
		rest = strings.TrimSpace(rest[close+1:])
		if rest == "" {
			return nil
		}
	}
	// Version specifier or legacy (versions).
	if rest[0] == '(' {
		if !strings.HasSuffix(rest, ")") || len(rest) < 3 {
			return fmt.Errorf("invalid version list")
		}
		return nil
	}
	ops := []string{"===", "==", "!=", "<=", ">=", "~=", "<", ">"}
	for len(rest) > 0 {
		matched := false
		for _, op := range ops {
			if strings.HasPrefix(rest, op) {
				rest = strings.TrimSpace(rest[len(op):])
				if rest == "" {
					return fmt.Errorf("missing version")
				}
				// version token until comma or end
				i := 0
				for i < len(rest) && rest[i] != ',' {
					i++
				}
				ver := strings.TrimSpace(rest[:i])
				if ver == "" || strings.ContainsAny(ver, "!<>=") {
					return fmt.Errorf("invalid version")
				}
				rest = strings.TrimSpace(rest[i:])
				if strings.HasPrefix(rest, ",") {
					rest = strings.TrimSpace(rest[1:])
				}
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("invalid requirement remainder")
		}
	}
	return nil
}

func validPEP508Name(name string) bool {
	if name == "" {
		return false
	}
	// packaging: letter/digit start; then letter/digit/._-
	for i, r := range name {
		ok := unicode.IsLetter(r) || unicode.IsDigit(r) || (i > 0 && (r == '.' || r == '_' || r == '-'))
		if !ok {
			return false
		}
	}
	return true
}
