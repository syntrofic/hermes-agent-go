package tuigateway

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func attachmentTestSession(t *testing.T) *liveSession {
	t.Helper()
	_, profile := setupToolsHome(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &liveSession{RuntimeID: mintRuntimeID(), ProfileHome: profile, CWD: cwd}
	sid := s.RuntimeID
	liveMu.Lock()
	liveByRuntime[sid] = s
	liveMu.Unlock()
	t.Cleanup(func() { liveMu.Lock(); defer liveMu.Unlock(); delete(liveByRuntime, sid) })
	return s
}
func TestFileAttachRPC(t *testing.T) {
	s := attachmentTestSession(t)
	call := func(p ownerParams, msg string) ownerParams {
		t.Helper()
		p["session_id"] = s.RuntimeID
		return ownerRPC(t, Conn{}, "file.attach", p, msg)
	}
	call(ownerParams{}, "path or data_url required")
	call(ownerParams{"path": "missing"}, "file not found on gateway and no data_url provided")
	call(ownerParams{"data_url": "data:text/plain;base64,!!!"}, "invalid data_url payload")
	file := filepath.Join(s.CWD, "a [b].txt")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	got := call(ownerParams{"path": `'./a [b].txt' extra`, "data_url": "ZmFrZQ=="}, "")
	if got["uploaded"] != false || got["path"] != file || got["ref_path"] != "a [b].txt" || got["ref_text"] != "@file:`a [b].txt`" {
		t.Fatal(got)
	}
	dir := filepath.Join(s.ProfileHome, "attachments")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a-2.txt", "a-3.txt"} {
		got = call(ownerParams{"path": "missing", "name": "../../a.txt", "data_url": "data:text/plain;charset=utf-8;base64, YW\nJj"}, "")
		if got["uploaded"] != true || got["path"] != filepath.Join(dir, name) || got["name"] != name {
			t.Fatal(got)
		}
		if data, err := os.ReadFile(got["path"].(string)); err != nil || string(data) != "abc" {
			t.Fatal(err, data)
		}
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
		t.Fatal(err, data)
	}
	outside := filepath.Join(t.TempDir(), "x.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(s.CWD, "link")); err != nil {
		t.Fatal(err)
	}
	got = call(ownerParams{"path": "./link"}, "")
	if got["uploaded"] != true || got["name"] != "x.txt" {
		t.Fatal(got)
	}
	if data, err := os.ReadFile(got["path"].(string)); err != nil || string(data) != "outside" {
		t.Fatal(err, data)
	}
}
func TestDropRPC(t *testing.T) {
	s := attachmentTestSession(t)
	call := func(text string) ownerParams {
		t.Helper()
		return ownerRPC(t, Conn{}, "input.detect_drop", ownerParams{"session_id": s.RuntimeID, "text": text}, "")
	}
	data, _ := imageFixture(t, 100)
	for _, name := range []string{"a b.png", "notes.md"} {
		if err := os.WriteFile(filepath.Join(s.CWD, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, txt := range []string{"", "x", "a b.png", "notes.md explain", "https://example.invalid/x.png", "./missing"} {
		if got := call(txt); got["matched"] != false {
			t.Fatal(txt, got)
		}
	}
	if got := call("./notes.md explain"); got["is_image"] != false || got["name"] != "notes.md" || got["text"] != "[User attached file: "+filepath.Join(s.CWD, "notes.md")+"]\nexplain" {
		t.Fatal(got)
	}
	if got := call(`"./a b.png" explain`); got["is_image"] != true || got["count"] != 1 || got["text"] != "explain" || got["width"] != 100 {
		t.Fatal(got)
	}
}
func TestPDFAttachRPC(t *testing.T) {
	s := attachmentTestSession(t)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	call := func(p ownerParams, msg string) ownerParams {
		t.Helper()
		p["session_id"] = s.RuntimeID
		return ownerRPC(t, Conn{}, "pdf.attach", p, msg)
	}
	call(ownerParams{}, "pdftoppm not installed (poppler-utils package required)")
	data, _ := imageFixture(t, 513)
	png := filepath.Join(bin, "fixture.png")
	if err := os.WriteFile(png, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAGE_FIXTURE", png)
	script := `#!/bin/sh
set -eu
case "$RENDER" in
empty) exit 0;;
failure) printf 'ignored\none\ntwo\nthree\n' >&2; exit 1;;
esac
[ "$1 $2 $3 $4 $5 $6 $7" = "-png -r 150 -f 2 -l 3" ]
[ -f "$8" ]
/bin/cp "$PAGE_FIXTURE" "$9-03.png"
/bin/cp "$PAGE_FIXTURE" "$9-02.png"
`
	if err := os.WriteFile(filepath.Join(bin, "pdftoppm"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	call(ownerParams{}, "path or content_base64 required")
	call(ownerParams{"data": "data:application/pdf;base64,"}, "decoded PDF is empty")
	call(ownerParams{"data": "QQ=="}, "payload is not a PDF (missing %PDF- magic bytes)")
	call(ownerParams{"data": "!"}, "data is not valid base64")
	call(ownerParams{"path": "missing.pdf"}, "PDF not found: missing.pdf")
	call(ownerParams{"path": png}, "not a PDF: fixture.png")
	path := filepath.Join(s.CWD, "sample.PDF")
	if err := os.WriteFile(path, []byte("%PDF-1.4"), 0600); err != nil {
		t.Fatal(err)
	}
	call(ownerParams{"path": path, "first_page": -1}, "first_page must be >= 1")
	call(ownerParams{"path": path, "first_page": 2, "last_page": 1}, "last_page must be >= first_page")
	call(ownerParams{"path": path, "last_page": "x"}, "first_page/last_page must be integers")
	call(ownerParams{"path": path, "last_page": 26}, "page range exceeds cap of 25 pages per attach call")
	t.Setenv("RENDER", "failure")
	call(ownerParams{"path": path}, "pdftoppm failed: one | two | three")
	t.Setenv("RENDER", "empty")
	call(ownerParams{"path": path}, "pdftoppm produced no pages (corrupt PDF?)")
	t.Setenv("RENDER", "")
	inline := "data:application/pdf;base64,\n" + base64.StdEncoding.EncodeToString([]byte("%PDF-1.4"))
	for i, p := range []ownerParams{{"content_base64": inline, "first_page": "2", "last_page": 3}, {"path": "sample.PDF", "first_page": 2, "last_page": 3}} {
		got := call(p, "")
		name := []string{"uploaded.pdf", "sample.PDF"}[i]
		if got["filename"] != name || got["text"] != "[User attached PDF: "+name+" (2 page(s))]" || got["count"] != 2*(i+1) || got["pages_attached"] != 2 {
			t.Fatal(got)
		}
		for j, page := range got["pages"].([]map[string]any) {
			f := page["path"].(string)
			if page["page"] != 2+j || page["token_estimate"] != 170 || !strings.HasPrefix(filepath.Base(f), "pdf_p0") || filepath.Dir(f) != filepath.Join(s.ProfileHome, "images") {
				t.Fatal(page)
			}
			if b, e := os.ReadFile(f); e != nil || !bytes.Equal(b, data) {
				t.Fatal(e)
			}
		}
	}
	if s.ImageCounter != 4 || len(s.AttachedImages) != 4 {
		t.Fatal(s.ImageCounter)
	}
}

func TestPDFAttachPoppler(t *testing.T) {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		t.Skip("requires Poppler")
	}
	s := attachmentTestSession(t)
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for i, obj := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /Resources << >> /MediaBox [0 0 72 36] >>"} {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := pdf.Len()
	pdf.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, n := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Root 1 0 R /Size 4 >>\nstartxref\n%d\n%%%%EOF\n", start)
	r := ownerRPC(t, Conn{}, "pdf.attach", ownerParams{"session_id": s.RuntimeID, "content_base64": base64.StdEncoding.EncodeToString(pdf.Bytes())}, "")
	pages := r["pages"].([]map[string]any)
	if len(pages) != 1 || pages[0]["width"] != 150 || pages[0]["height"] != 75 || pages[0]["page"] != 1 {
		t.Fatal(r)
	}
}
