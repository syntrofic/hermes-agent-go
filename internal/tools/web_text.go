package tools

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	webImageMD    = regexp.MustCompile(`!\[([^\]]*)\]\(\s*data:image/[^;]+;base64,[A-Za-z0-9+/=\s]+\)`)
	webImageParen = regexp.MustCompile(`\(\s*data:image/[^;]+;base64,[A-Za-z0-9+/=\s]+\)`)
	webImageBare  = regexp.MustCompile(`data:image/[^;]+;base64,[A-Za-z0-9+/=]+`)
)

func webCleanImages(s string) string {
	if !strings.Contains(s, "data:image/") {
		return s
	}
	s = webImageMD.ReplaceAllStringFunc(s, func(m string) string {
		alt := strings.TrimSpace(m[2:strings.Index(m, "]")])
		if alt == "" {
			return "[IMAGE]"
		}
		return "[IMAGE: " + alt + "]"
	})
	return webImageBare.ReplaceAllString(webImageParen.ReplaceAllString(s, "[IMAGE]"), "[IMAGE]")
}

func webBinaryKind(text string) string {
	var b strings.Builder
	for _, r := range webCut(text, 32) {
		if r > 0 && r <= 255 {
			b.WriteByte(byte(r))
		}
	}
	head := b.String()
	for _, entry := range []struct{ prefix, kind string }{
		{"\x89PNG\r\n\x1a\n", "PNG image data"}, {"\xff\xd8\xff", "JPEG image data"},
		{"GIF87a", "GIF image data"}, {"GIF89a", "GIF image data"},
		{"PK\x03\x04", "ZIP archive (also docx/xlsx/jar/apk)"}, {"PK\x05\x06", "ZIP archive (empty)"},
		{"\x1f\x8b", "gzip compressed data"}, {"BZh", "bzip2 compressed data"},
		{"\xfd7zXZ", "xz compressed data"}, {"7z\xbc\xaf\x27\x1c", "7-Zip archive"},
		{"\x7fELF", "ELF executable"}, {"\xcf\xfa\xed\xfe", "Mach-O executable (64-bit)"}, {"\xca\xfe\xba\xbe", "Mach-O universal binary / Java class"},
		{"SQLite format 3", "SQLite database"}, {"OggS", "Ogg container"}, {"fLaC", "FLAC audio"},
		{"II*", "TIFF image data (little-endian)"}, {"MM*", "TIFF image data (big-endian)"},
	} {
		if strings.HasPrefix(head, entry.prefix) {
			return entry.kind
		}
	}
	return ""
}

func webBudget(page webPage, dir string, limit int) webPage {
	if page.Error == "" {
		if kind := webBinaryKind(page.Content); kind != "" {
			page.Content = ""
			page.Error = "URL returned binary content (" + kind + "), not a page. Download it with the terminal (curl -L -o) and use read_file (SQLite/Office/PDF auto-extract) or terminal utilities on the file."
			return page
		}
	}
	page.Content = webCleanImages(page.Content)
	page.Title = webCleanImages(page.Title)
	page.Error = webCleanImages(page.Error)
	if utf8.RuneCountInString(page.Content) > limit {
		path := storeWebText(dir, page.URL, page.Content)
		page.Content = webTruncate(page.Content, path, limit)
	}
	return page
}

func webTruncate(text, path string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	chars := []rune(text)
	nh := limit * 3 / 4
	nt := limit - nh
	head, tail := chars[:nh], chars[len(chars)-nt:]
	for i := len(head) - 1; i*2 > nh; i-- {
		if head[i] == '\n' {
			head = head[:i]
			break
		}
	}
	for i := 0; i*2 < nt; i++ {
		if tail[i] == '\n' {
			tail = tail[i+1:]
			break
		}
	}
	h, t := string(head), string(tail)
	footer := fmt.Sprintf("\n\n──────── [TRUNCATED] ────────\nShowing %s chars (head) + %s chars (tail) of %s total clean characters.\n", commaInt(len(head)), commaInt(len(tail)), commaInt(len(chars)))
	if path != "" {
		footer += fmt.Sprintf("Full text saved to: %s\nTo read the omitted middle: read_file path=\"%s\" offset=%d limit=200  (the file is the complete page; raise/lower offset to page through it).", path, path, strings.Count(h, "\n")+2)
	} else {
		footer += "Full text could not be stored; re-run web_extract on a more specific URL or open it in the browser for the complete page."
	}
	return h + "\n\n[... middle omitted — see footer ...]\n\n" + t + footer + "\n" + strings.Repeat("─", 29)
}
