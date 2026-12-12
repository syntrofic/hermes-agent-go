package tuigateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const pdfUploadLimit = 50 << 20
const pdfPageLimit = 25

var pdfDataPrefix = regexp.MustCompile(`^data:application/pdf[a-zA-Z0-9.+-]*;base64,`)

func attachmentInt(v any, def int) (int, error) {
	if v == nil {
		return def, nil
	}
	switch n := v.(type) {
	case int:
		return n, nil
	case float64:
		return int(n), nil
	case int64:
		return int(n), nil
	case bool:
		if n {
			return 1, nil
		}
		return 0, nil
	case json.Number:
		if x, e := n.Float64(); e == nil {
			return int(x), nil
		}
	}
	return strconv.Atoi(strings.TrimSpace(strOrEmpty(v)))
}

func pdfPageRange(id any, p map[string]any) (int, int, any) {
	first, e1 := attachmentInt(p["first_page"], 1)
	if v := p["first_page"]; v == "" || v == false || v == 0 || v == float64(0) || v == json.Number("0") {
		first, e1 = 1, nil
	}
	last, e2 := attachmentInt(p["last_page"], first+pdfPageLimit-1)
	if e1 != nil || e2 != nil {
		return 0, 0, Err(id, 4015, "first_page/last_page must be integers")
	}
	if first < 1 {
		return 0, 0, Err(id, 4015, "first_page must be >= 1")
	}
	if last < first {
		return 0, 0, Err(id, 4015, "last_page must be >= first_page")
	}
	if last-first >= pdfPageLimit {
		return 0, 0, Err(id, 4019, "page range exceeds cap of 25 pages per attach call")
	}
	return first, last, nil
}

func pdfSource(id any, p map[string]any, dir, cwd string) (string, string, any) {
	path := strings.TrimSpace(strOrEmpty(p["path"]))
	raw := strOrEmpty(p["content_base64"])
	if raw == "" {
		raw = strOrEmpty(p["data"])
	}
	if raw = strings.TrimSpace(raw); raw != "" {
		data, code, msg := decodeAttachment(raw, pdfDataPrefix, pdfUploadLimit, "PDF")
		if code != 0 {
			return "", "", Err(id, code, msg)
		}
		if len(data) == 0 {
			return "", "", Err(id, 4017, "decoded PDF is empty")
		}
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			return "", "", Err(id, 4017, "payload is not a PDF (missing %PDF- magic bytes)")
		}
		path = filepath.Join(dir, "input.pdf")
		if err := os.WriteFile(path, data, 0600); err != nil {
			return "", "", Err(id, 5028, err.Error())
		}
		name := strOrEmpty(p["filename"])
		if name == "" {
			name = "uploaded.pdf"
		}
		return path, name, nil
	}
	if path == "" {
		return "", "", Err(id, 4015, "path or content_base64 required")
	}
	resolved := resolveImagePath(path, cwd)
	st, err := os.Stat(resolved)
	if err != nil || !st.Mode().IsRegular() {
		return "", "", Err(id, 4016, "PDF not found: "+path)
	}
	if !strings.EqualFold(filepath.Ext(resolved), ".pdf") {
		return "", "", Err(id, 4016, "not a PDF: "+filepath.Base(resolved))
	}
	if st.Size() > pdfUploadLimit {
		return "", "", Err(id, 4018, "PDF too large; cap is 50 MB")
	}
	return resolved, filepath.Base(resolved), nil
}

// Only the tail of renderer diagnostics appears on the wire.
type pdfDiagnostic []byte

func (d *pdfDiagnostic) Write(p []byte) (int, error) {
	const maxBytes = 16 << 10
	n := len(p)
	if n >= maxBytes {
		*d = append((*d)[:0], p[n-maxBytes:]...)
	} else {
		if extra := n + len(*d) - maxBytes; extra > 0 {
			*d = (*d)[extra:]
		}
		*d = append(*d, p...)
	}
	return n, nil
}

func attachPDF(c Conn, id any, p map[string]any, s attachmentSession) any {
	bin, err := exec.LookPath("pdftoppm")
	if err != nil {
		return Err(id, 5028, "pdftoppm not installed (poppler-utils package required)")
	}
	dir, err := os.MkdirTemp("", "pdf_attach_")
	if err != nil {
		return Err(id, 5028, err.Error())
	}
	defer os.RemoveAll(dir)
	path, name, failure := pdfSource(id, p, dir, s.cwd)
	if failure != nil {
		return failure
	}
	first, last, failure := pdfPageRange(id, p)
	if failure != nil {
		return failure
	}
	parent := context.Background()
	if c.transport != nil && c.transport.ctx != nil {
		parent = c.transport.ctx
	}
	ctx, cancel := context.WithTimeout(parent, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-png", "-r", "150", "-f", strconv.Itoa(first), "-l", strconv.Itoa(last), path, filepath.Join(dir, "page"))
	var stdout, stderr pdfDiagnostic
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = time.Second
	if err = cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return Err(id, 5028, "pdftoppm timed out (>120s)")
		}
		if len(stderr) == 0 {
			stderr = stdout
		}
		lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(stderr), "\r\n", "\n")), "\n")
		return Err(id, 5028, "pdftoppm failed: "+strings.Join(lines[max(0, len(lines)-3):], " | "))
	}
	// ReadDir preserves lexicographic page order, even for zero-padded numbers.
	files, err := os.ReadDir(dir)
	if err != nil {
		return Err(id, 5028, err.Error())
	}
	var rendered []string
	for _, f := range files {
		if f.Type().IsRegular() && strings.HasPrefix(f.Name(), "page-") && strings.HasSuffix(f.Name(), ".png") {
			rendered = append(rendered, f.Name())
		}
	}
	if len(rendered) == 0 {
		return Err(id, 5028, "pdftoppm produced no pages (corrupt PDF?)")
	}
	if len(rendered) > pdfPageLimit {
		return Err(id, 5028, "pdftoppm produced too many pages")
	}
	dest, err := openImageDirectory(s.profile, false, true)
	if err != nil {
		return Err(id, 5028, err.Error())
	}
	defer dest.Close()
	pages := make([]map[string]any, 0, len(rendered))
	paths := make([]string, 0, len(rendered))
	committed := false
	defer func() {
		if !committed {
			for _, path := range paths {
				_ = os.Remove(path)
			}
		}
	}()
	for i, file := range rendered {
		num := strings.TrimSuffix(strings.TrimPrefix(file, "page-"), ".png")
		n, e := strconv.Atoi(num)
		if e != nil {
			n = first + i
		}
		data, e := os.ReadFile(filepath.Join(dir, file))
		if e != nil {
			return Err(id, 5028, e.Error())
		}
		out, e := stageImageWithPrefix(dest, ".png", data, "pdf_p"+num+"_")
		if e != nil {
			return Err(id, 5028, e.Error())
		}
		paths = append(paths, out)
		info := map[string]any{"path": out, "page": n}
		includeDimensions(info, out)
		pages = append(pages, info)
	}
	count, ok := s.queue(paths, true)
	if !ok {
		return Err(id, 4001, "session not found")
	}
	committed = true
	return OK(id, map[string]any{"attached": true, "filename": name, "pages_attached": len(pages), "pages": pages, "count": count, "text": fmt.Sprintf("[User attached PDF: %s (%d page(s))]", name, len(pages))})
}
