package tuigateway

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"golang.org/x/sys/unix"
)

const imageUploadLimit = 25 << 20
const imageCountLimit = 10

var imageDataPrefix = regexp.MustCompile(`^data:image/[a-zA-Z0-9.+-]*;base64,`)
var nativeImageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif"}
var imageExtensions = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true, ".tif": true, ".tiff": true, ".svg": true, ".ico": true}

func init() {
	for _, method := range []string{"clipboard.paste", "image.attach", "image.attach_bytes", "image.detach"} {
		Register(method, imageHandler(method))
	}
}

func uploadedImage(params map[string]any) (data []byte, ext string, code int, message string) {
	raw := strOrEmpty(params["content_base64"])
	if raw == "" {
		raw = strOrEmpty(params["data"])
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, "", 4015, "content_base64 required"
	}
	data, code, message = decodeAttachment(raw, imageDataPrefix, imageUploadLimit, "image")
	if code != 0 {
		return nil, "", code, message
	}
	if len(data) == 0 {
		return nil, "", 4017, "image is empty"
	}
	if filename := strOrEmpty(params["filename"]); filename != "" {
		ext = strings.ToLower(filepath.Ext(filename))
	} else if hint := strings.TrimLeft(strings.ToLower(strings.TrimSpace(strOrEmpty(params["ext"]))), "."); hint != "" {
		ext = "." + hint
	}
	if ext == "" {
		ext = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif", "image/bmp": ".bmp"}[clipboard.MIME(data)]
		if ext == "" {
			ext = ".png"
		}
	}
	if !imageExtensions[ext] {
		return nil, "", 4016, "unsupported image extension: " + ext
	}
	return data, ext, 0, ""
}

// Keep the directory open from authorization through creation. A renamed
// cache or a symlink swapped in after a path check must not redirect writes.
func openImageDirectory(profile string, owner, create bool) (*os.File, error) {
	cur, err := os.Open(profile)
	if err != nil {
		return nil, err
	}
	steps := []string{"images"}
	if owner {
		steps = []string{"cache", "images"}
	}
	for _, step := range steps {
		if create {
			if e := unix.Mkdirat(int(cur.Fd()), step, 0700); e != nil && e != unix.EEXIST {
				cur.Close()
				return nil, e
			}
		}
		fd, e := unix.Openat(int(cur.Fd()), step, unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_RDONLY|unix.O_NOFOLLOW, 0)
		name := filepath.Join(cur.Name(), step)
		cur.Close()
		if e != nil {
			return nil, e
		}
		cur = os.NewFile(uintptr(fd), name)
	}
	return cur, nil
}

func stageImage(dir *os.File, ext string, data []byte) (string, error) {
	return stageImageWithPrefix(dir, ext, data, "upload_")
}

func stageImageWithPrefix(dir *os.File, ext string, data []byte, prefix string) (string, error) {
	name := prefix + rand.Text() + ext
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_CLOEXEC|unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW, 0600)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir.Name(), name)
	out := os.NewFile(uintptr(fd), path)
	if _, err = out.Write(data); err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = unix.Unlinkat(int(dir.Fd()), name, 0)
		return "", err
	}
	return path, nil
}

func splitImageInput(raw string) (string, string) {
	if raw == "" {
		return "", ""
	}
	quote := raw[0]
	quoted := quote == '\'' || quote == '"'
	start := 0
	if quoted {
		start = 1
	}
	for i := start; i < len(raw); i++ {
		if raw[i] == '\\' && i+1 < len(raw) && (quoted || raw[i+1] == ' ') {
			i++
			continue
		}
		if quoted && raw[i] == quote || !quoted && raw[i] == ' ' {
			return strings.ReplaceAll(raw[start:i], "\\ ", " "), strings.TrimSpace(raw[i+1:])
		}
	}
	return strings.ReplaceAll(raw[start:], "\\ ", " "), ""
}

func resolveImagePath(raw, cwd string) string {
	if len(raw) > 1 && raw[0] == raw[len(raw)-1] && (raw[0] == '"' || raw[0] == '\'') {
		raw = raw[1 : len(raw)-1]
	}
	raw = strings.ReplaceAll(raw, "\\ ", " ")
	if strings.HasPrefix(raw, "file://") {
		uri, err := url.Parse(raw)
		if err != nil || uri.Host != "" && uri.Host != "localhost" {
			return ""
		}
		raw = uri.Path
	}
	if strings.Contains(raw, "://") {
		return ""
	}
	if strings.HasPrefix(raw, "~/") {
		raw = filepath.Join(os.Getenv("HOME"), raw[2:])
	}
	if strings.Contains(raw, "$") {
		raw = os.ExpandEnv(raw)
	}
	if len(raw) >= 3 && raw[1] == ':' && (raw[2] == '/' || raw[2] == '\\') {
		raw = filepath.Join("/mnt", strings.ToLower(raw[:1]), strings.ReplaceAll(raw[3:], "\\", "/"))
	}
	if !filepath.IsAbs(raw) {
		if cwd == "" {
			cwd = os.Getenv("TERMINAL_CWD")
		}
		raw = filepath.Join(cwd, raw)
	}
	full, err := filepath.Abs(raw)
	if err != nil {
		return ""
	}
	if info, err := os.Stat(full); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	if info, err := os.Lstat(full); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(full)
		if err != nil {
			return ""
		}
		return resolved
	}
	return full
}

func locateImage(raw, cwd string) (path, token, rest string) {
	if raw == "" {
		return "", "", ""
	}
	token, rest = splitImageInput(raw)
	if p := resolveImagePath(raw, cwd); p != "" {
		return p, token, ""
	}
	if p := resolveImagePath(token, cwd); p != "" {
		return p, token, rest
	}
	if raw[0] != '"' && raw[0] != '\'' {
		for idx := strings.LastIndexByte(raw, ' '); idx > 0; idx = strings.LastIndexByte(raw[:idx], ' ') {
			if p := resolveImagePath(strings.TrimSpace(raw[:idx]), cwd); p != "" {
				return p, token, strings.TrimSpace(raw[idx+1:])
			}
		}
	}
	return "", token, rest
}

// Do not block liveMu if a queued file has become a pipe.
func openAttachedImage(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("not an image: %s", filepath.Base(path))
	}
	return f, nil
}

func includeDimensions(result map[string]any, path string) {
	f, err := openAttachedImage(path)
	if err != nil {
		return
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(io.LimitReader(f, imageUploadLimit))
	if err != nil {
		return
	}
	result["width"], result["height"] = cfg.Width, cfg.Height
	result["token_estimate"] = max(1, (cfg.Width+511)/512) * max(1, (cfg.Height+511)/512) * 85
}

func imageHandler(method string) Handler {
	return func(c Conn, rid any, params map[string]any) any {
		if c.Authority != nil {
			return c.ownerImage(method, rid, params)
		}
		sid := strOrEmpty(params["session_id"])
		liveMu.Lock()
		s := liveByRuntime[sid]
		if s == nil {
			liveMu.Unlock()
			return Err(rid, 4001, "session not found")
		}
		profile, cwd := s.ProfileHome, s.CWD
		if profile == "" {
			profile = home.Dir()
		}
		raw := strings.TrimSpace(strOrEmpty(params["path"]))
		if method == "image.detach" {
			defer liveMu.Unlock()
			if raw == "" {
				return Err(rid, 4015, "path required")
			}
			before := len(s.AttachedImages)
			remaining := make([]string, 0, before)
			for _, p := range s.AttachedImages {
				if p != raw {
					remaining = append(remaining, p)
				}
			}
			s.AttachedImages = remaining
			return OK(rid, map[string]any{"detached": len(remaining) != before, "count": len(remaining)})
		}
		liveMu.Unlock()
		result := map[string]any{"attached": true}
		var path string
		if method == "image.attach" {
			if raw == "" {
				return Err(rid, 4015, "path required")
			}
			var token, rest string
			path, token, rest = locateImage(raw, cwd)
			if path == "" {
				return Err(rid, 4016, "image not found: "+token)
			}
			if !imageExtensions[strings.ToLower(filepath.Ext(path))] {
				return Err(rid, 4016, "unsupported image: "+filepath.Base(path))
			}
			result["remainder"], result["text"] = rest, rest
		} else {
			if err := os.MkdirAll(profile, 0700); err != nil {
				return Err(rid, 5027, "write failed: "+err.Error())
			}
			directory, err := openImageDirectory(profile, false, true)
			if err != nil {
				return Err(rid, 5027, "write failed: "+err.Error())
			}
			defer directory.Close()
			dir := directory.Name()
			if method == "clipboard.paste" {
				liveMu.Lock()
				s.ImageCounter++
				count := s.ImageCounter
				liveMu.Unlock()
				path = filepath.Join(dir, fmt.Sprintf("clip_%s_%d.png", time.Now().Format("20060102_150405"), count))
				// Reserve the name so two sessions cannot overwrite each other.
				f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if os.IsExist(e) {
					f, e = os.CreateTemp(dir, "clip_*.png")
				}
				if e != nil {
					return Err(rid, 5027, "write failed: "+e.Error())
				}
				path = f.Name()
				f.Close()
				if !clipboard.Save(path) {
					_ = os.Remove(path)
					liveMu.Lock()
					if s.ImageCounter == count {
						s.ImageCounter--
					}
					liveMu.Unlock()
					msg := "No image found in clipboard"
					if clipboard.HasImage() {
						msg = "Clipboard has image but extraction failed"
					}
					return OK(rid, map[string]any{"attached": false, "message": msg})
				}
			} else {
				data, ext, code, message := uploadedImage(params)
				if code != 0 {
					return Err(rid, code, message)
				}
				path, err = stageImage(directory, ext, data)
				if err != nil {
					return Err(rid, 5027, "write failed: "+err.Error())
				}
				result["bytes"], result["remainder"] = len(data), ""
			}
		}
		name := filepath.Base(path)
		result["name"], result["path"] = name, path
		if method != "clipboard.paste" && (result["text"] == nil || result["text"] == "") {
			result["text"] = "[User attached image: " + name + "]"
		}
		includeDimensions(result, path)
		liveMu.Lock()
		defer liveMu.Unlock()
		if liveByRuntime[sid] != s {
			if method != "image.attach" {
				_ = os.Remove(path)
			}
			return Err(rid, 4001, "session not found")
		}
		if method == "image.attach_bytes" {
			s.ImageCounter++
		}
		s.AttachedImages = append(s.AttachedImages, path)
		result["count"] = len(s.AttachedImages)
		return OK(rid, result)
	}
}

// takeSessionImages is called under liveMu when a local turn starts. A
// failed read leaves the queue available for correction and retry.
func takeSessionImages(s *liveSession) ([]chatcompletions.Image, error) {
	if len(s.AttachedImages) > imageCountLimit {
		return nil, fmt.Errorf("too many images")
	}
	var images []chatcompletions.Image
	for _, path := range s.AttachedImages {
		f, err := openAttachedImage(path)
		if err != nil {
			return nil, err
		}
		st, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, err
		}
		if st.Size() > imageUploadLimit {
			f.Close()
			return nil, fmt.Errorf("image too large (%d bytes; cap is 25 MB)", st.Size())
		}
		data, err := io.ReadAll(io.LimitReader(f, imageUploadLimit+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > imageUploadLimit {
			return nil, fmt.Errorf("image too large (%d bytes; cap is 25 MB)", len(data))
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return nil, fmt.Errorf("invalid image: %s", filepath.Base(path))
		}
		images = append(images, chatcompletions.Image{MIME: clipboard.MIME(data), Base64: base64.StdEncoding.EncodeToString(data)})
	}
	s.AttachedImages = nil
	s.ImageCounter = 0
	return images, nil
}

func decodeAttachment(raw string, prefix *regexp.Regexp, limit int, label string) ([]byte, int, string) {
	if m := prefix.FindStringIndex(raw); m != nil {
		raw = raw[m[1]:]
	}
	raw = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, raw)
	tooLarge := func(n int) ([]byte, int, string) {
		return nil, 4018, fmt.Sprintf("%s too large (%d bytes; cap is %d MB)", label, n, limit>>20)
	}
	if len(raw) > base64.StdEncoding.EncodedLen(limit) {
		return tooLarge(len(raw)*3/4 - (len(raw) - len(strings.TrimRight(raw, "="))))
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, 4017, "data is not valid base64"
	}
	if len(data) > limit {
		return tooLarge(len(data))
	}
	return data, 0, ""
}
