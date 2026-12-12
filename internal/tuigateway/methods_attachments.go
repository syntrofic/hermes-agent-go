package tuigateway

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const fileUploadLimit = 256 << 20

var fileDataPrefix = regexp.MustCompile(`(?i)^data:[^;,]*(?:;[^;,=]+=[^;,]+)*;base64,`)
var attachmentControls = regexp.MustCompile(`[\x00-\x1f]+`)
var pathStart = regexp.MustCompile(`^(?:/|~|\.\.?/|[A-Za-z]:[/\\])`)

func init() {
	Register("file.attach", attachmentHandler(attachFile))
	Register("input.detect_drop", attachmentHandler(detectDrop))
	Register("pdf.attach", attachmentHandler(attachPDF))
}

type attachmentSession struct {
	live              *liveSession
	sid, profile, cwd string
}

func attachmentHandler(h func(Conn, any, map[string]any, attachmentSession) any) Handler {
	return func(c Conn, id any, p map[string]any) any {
		sid := strOrEmpty(p["session_id"])
		liveMu.Lock()
		l := liveByRuntime[sid]
		if l == nil {
			liveMu.Unlock()
			return Err(id, 4001, "session not found")
		}
		s := attachmentSession{l, sid, l.ProfileHome, l.CWD}
		liveMu.Unlock()
		if s.profile == "" {
			s.profile = home.Dir()
		}
		if s.cwd == "" {
			s.cwd = os.Getenv("TERMINAL_CWD")
		}
		if s.cwd == "" {
			s.cwd, _ = os.Getwd()
		}
		return h(c, id, p, s)
	}
}
func (s attachmentSession) queue(paths []string, generated bool) (int, bool) {
	liveMu.Lock()
	defer liveMu.Unlock()
	if liveByRuntime[s.sid] != s.live {
		return 0, false
	}
	s.live.AttachedImages = append(s.live.AttachedImages, paths...)
	if generated {
		s.live.ImageCounter += len(paths)
	}
	return len(s.live.AttachedImages), true
}
func detectDrop(c Conn, id any, p map[string]any, s attachmentSession) any {
	raw := strings.TrimSpace(strOrEmpty(p["text"]))
	no := func() any { return OK(id, map[string]any{"matched": false}) }
	if raw == "" {
		return no()
	}
	trimmed := raw
	if raw[0] == '\'' || raw[0] == '"' {
		trimmed = raw[1:]
	}
	if !strings.HasPrefix(raw, "file://") && !pathStart.MatchString(trimmed) {
		return no()
	}
	path, _, rest := locateImage(raw, s.cwd)
	if path == "" {
		return no()
	}
	img := imageExtensions[strings.ToLower(filepath.Ext(path))]
	r := map[string]any{"matched": true, "path": path, "is_image": img}
	if img {
		includeDimensions(r, path)
		count, ok := s.queue([]string{path}, false)
		if !ok {
			return Err(id, 4001, "session not found")
		}
		if rest == "" {
			rest = "[User attached image: " + filepath.Base(path) + "]"
		}
		r["text"], r["count"] = rest, count
	} else {
		if rest != "" {
			rest = "\n" + rest
		}
		r["name"], r["text"] = filepath.Base(path), "[User attached file: "+path+"]"+rest
	}
	return OK(id, r)
}

func refValue(path string) string {
	if strings.IndexFunc(path, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("()[]{}<>\"'`", r) }) >= 0 {
		for _, r := range "`\"'" {
			if !strings.ContainsRune(path, r) {
				return string(r) + path + string(r)
			}
		}
	}
	return path
}

func attachmentName(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.Trim(strings.TrimSpace(attachmentControls.ReplaceAllString(name, "_")), ".")
	if name == "" || name == string(filepath.Separator) {
		return "attachment"
	}
	return name
}

func attachmentRelative(dir, path string) (string, bool) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || !filepath.IsLocal(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// Keep the directory open throughout creation and cleanup. No symlink or
// previous upload may become the destination, even for concurrent clients.
func stageFile(profile, filename string, src io.Reader) (string, error) {
	if err := os.MkdirAll(profile, 0700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(profile)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if err := root.Mkdir("attachments", 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", err
	}
	st, err := root.Lstat("attachments")
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("invalid attachments directory")
	}
	dir, err := root.OpenRoot("attachments")
	if err != nil {
		return "", err
	}
	defer dir.Close()
	ext := filepath.Ext(filename)
	stem := strings.TrimSuffix(filename, ext)
	for n := 1; ; n++ {
		name := filename
		if n > 1 {
			name = stem + "-" + strconv.Itoa(n) + ext
		}
		f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = io.Copy(f, src)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = dir.Remove(name)
			return "", err
		}
		return filepath.Join(profile, "attachments", name), nil
	}
}

func attachFile(c Conn, id any, p map[string]any, s attachmentSession) any {
	path := strings.TrimSpace(strOrEmpty(p["path"]))
	data := strings.TrimSpace(strOrEmpty(p["data_url"]))
	name := strings.TrimSpace(strOrEmpty(p["name"]))
	if path == "" && data == "" {
		return Err(id, 4015, "path or data_url required")
	}
	ok := func(target string, uploaded bool) any {
		ref, inside := attachmentRelative(s.cwd, target)
		if !inside {
			ref = target
		}
		return OK(id, map[string]any{"attached": true, "name": filepath.Base(target), "path": target, "ref_path": ref, "ref_text": "@file:" + refValue(ref), "uploaded": uploaded})
	}
	var src io.Reader
	if resolved, _, _ := locateImage(path, s.cwd); resolved != "" {
		real, err := filepath.EvalSymlinks(resolved)
		if err != nil {
			return Err(id, 5028, err.Error())
		}
		_, inside := attachmentRelative(s.cwd, real)
		_, staged := attachmentRelative(filepath.Join(s.profile, "uploads"), real)
		if inside && !staged {
			return ok(real, false)
		}
		f, err := openAttachedImage(real)
		if err != nil {
			return Err(id, 5028, err.Error())
		}
		defer f.Close()
		name, src = filepath.Base(real), f
	} else {
		if data == "" {
			return Err(id, 5028, "file not found on gateway and no data_url provided")
		}
		b, code, msg := decodeAttachment(data, fileDataPrefix, fileUploadLimit, "attachment")
		if code == 4017 {
			return Err(id, 5028, "invalid data_url payload")
		}
		if code != 0 {
			return Err(id, 5028, msg)
		}
		src = bytes.NewReader(b)
		if name == "" {
			name = path
		}
	}
	target, err := stageFile(s.profile, attachmentName(name), src)
	if err != nil {
		return Err(id, 5028, err.Error())
	}
	return ok(target, true)
}
