package tuigateway

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

// Official methods_complete.py paste.collapse: park a large paste under
// <HERMES_HOME>/pastes/paste_<n>_<HHMMSS>.txt and answer the placeholder the
// composer shows instead. <n> is a process-wide counter that advances on every
// non-empty call, even one that then fails (Python increments first).

var (
	pasteMu      sync.Mutex
	pasteCounter int
)

func resetPasteCounter() { pasteMu.Lock(); pasteCounter = 0; pasteMu.Unlock() }

type pasteCollapseResult struct {
	Placeholder string `json:"placeholder"`
	Path        string `json:"path"`
	Lines       int    `json:"lines"`
}

func init() {
	Register("paste.collapse", func(c Conn, rid any, params map[string]any) any {
		text, present := params["text"]
		if !present {
			text = ""
		}
		if !PyTruthy(text) {
			return Err(rid, 4004, "empty paste")
		}
		pasteMu.Lock()
		pasteCounter++
		n := pasteCounter
		pasteMu.Unlock()
		// text.count("\n") + 1: str counts substrings, list counts equal elements.
		var newlines int
		switch v := text.(type) {
		case string:
			newlines = strings.Count(v, "\n")
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok && s == "\n" {
					newlines++
				}
			}
		default:
			return HandlerError(rid, fmt.Sprintf("'%s' object has no attribute 'count'", PyTypeName(text)))
		}
		lines := newlines + 1
		dir := filepath.Join(home.Dir(), "pastes")
		if err := os.MkdirAll(dir, 0o777); err != nil {
			return HandlerError(rid, err.Error())
		}
		s, ok := text.(string)
		if !ok {
			return HandlerError(rid, "data must be str, not "+PyTypeName(text))
		}
		file := filepath.Join(dir, fmt.Sprintf("paste_%d_%s.txt", n, time.Now().Format("150405")))
		if err := os.WriteFile(file, []byte(s), 0o666); err != nil {
			return HandlerError(rid, err.Error())
		}
		return OK(rid, pasteCollapseResult{
			Placeholder: fmt.Sprintf("[Pasted text #%d: %d lines \u2192 %s]", n, lines, file),
			Path:        file,
			Lines:       lines,
		})
	})
}
