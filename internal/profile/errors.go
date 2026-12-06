package profile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const (
	TypeValueError        = "ValueError"
	TypeFileExistsError   = "FileExistsError"
	TypeFileNotFoundError = "FileNotFoundError"
)

type valueError struct{ msg string }

func (e valueError) Error() string       { return e.msg }
func (e valueError) RefusalType() string { return TypeValueError }

type fileExistsError struct{ msg string }

func (e fileExistsError) Error() string        { return e.msg }
func (e fileExistsError) RefusalType() string  { return TypeFileExistsError }
func (e fileExistsError) Is(target error) bool { return target == os.ErrExist }

type fileNotFoundError struct{ msg string }

func (e fileNotFoundError) Error() string        { return e.msg }
func (e fileNotFoundError) RefusalType() string  { return TypeFileNotFoundError }
func (e fileNotFoundError) Is(target error) bool { return target == os.ErrNotExist }

// IsRefusal reports whether err is a CREATE_REFUSALS member.
func IsRefusal(err error) bool {
	if err == nil {
		return false
	}
	var r interface{ RefusalType() string }
	return errors.As(err, &r)
}

// RefusalType returns the CREATE_REFUSALS type name for err.
func RefusalType(err error) string {
	var r interface{ RefusalType() string }
	if errors.As(err, &r) {
		return r.RefusalType()
	}
	return fmt.Sprintf("%T", err)
}

// RedactCreateText is official redact_create_text.
func RedactCreateText(text string) string {
	return redact.DerivedText(text)
}

// RefusalData is refusal()'s (message, error.data).
func RefusalData(err error) (message string, data map[string]any) {
	message = RedactCreateText(err.Error())
	const chunk, items = 200, 8
	kept := chunk * items
	shown := message
	trunc := " … [truncated]"
	if len([]rune(shown)) > kept { // keep it simple: byte length like Python for ASCII errors
		if len(shown) > kept {
			shown = shown[:kept-len(trunc)] + trunc
		}
	}
	parts := []string{}
	for i := 0; i < len(shown); i += chunk {
		end := i + chunk
		if end > len(shown) {
			end = len(shown)
		}
		parts = append(parts, shown[i:end])
	}
	data = map[string]any{"type": RefusalType(err), "message_parts": parts}
	return message, data
}

func profileExistsError(canon string) error {
	return fileExistsError{msg: fmt.Sprintf(
		"A profile named '%s' already exists. Switch to it with `hermes profile use %s`, see all profiles with `hermes profile list`, or choose a different name.",
		canon, canon)}
}

func unknownSourceError(label, dir string) error {
	return fileNotFoundError{msg: fmt.Sprintf("Source profile '%s' does not exist at %s", label, dir)}
}

// DisplayHome is display_hermes_home(path): replace $HOME with ~/.
func DisplayHome(path string) string {
	h, err := os.UserHomeDir()
	if err != nil || h == "" {
		h = os.Getenv("HOME")
	}
	if h == "" {
		return path
	}
	sep := string(filepath.Separator)
	if path == h {
		return "~"
	}
	prefix := h + sep
	if strings.HasPrefix(path, prefix) {
		return "~/" + filepath.ToSlash(path[len(prefix):])
	}
	return path
}

func invalidEmptyName() error {
	return valueError{msg: "Profile name is required."}
}
