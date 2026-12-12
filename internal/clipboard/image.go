package clipboard

import (
	"bytes"
	"encoding/base64"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"

	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

func nonempty(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

// An empty path means the caller only wants a format probe. Never access
// the macOS file-url flavor unless the clipboard advertises that flavor.
func (b backend) image(path string) bool {
	if b.platform == "darwin" {
		return b.mac(path)
	}
	if b.platform == "windows" {
		for _, tool := range b.tools() {
			if !b.available(tool) {
				continue
			}
			if out, ok := b.run(5, nil, tool, "-NoProfile", "-NonInteractive", "-Command", "echo ok"); ok && bytes.Contains(out, []byte("ok")) {
				return b.powerShell(tool, path)
			}
		}
		return false
	}
	if b.wsl && b.available("powershell.exe") && b.powerShell("powershell.exe", path) {
		return true
	}
	if b.wayland && b.available("wl-paste") && b.waylandImage(path) {
		return true
	}
	if !b.available("xclip") {
		return false
	}
	types, ok := b.run(3, nil, "xclip", "-selection", "clipboard", "-t", "TARGETS", "-o")
	if !bytes.Contains(types, []byte("image/png")) {
		return false
	}
	if path == "" {
		return ok
	}
	data, ok := b.run(5, nil, "xclip", "-selection", "clipboard", "-t", "image/png", "-o")
	return ok && len(data) > 0 && os.WriteFile(path, data, 0644) == nil
}

func (b backend) waylandImage(path string) bool {
	raw, ok := b.run(3, nil, "wl-paste", "--list-types")
	if !ok {
		return false
	}
	types := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if path == "" {
		return slices.ContainsFunc(types, func(typ string) bool { return strings.HasPrefix(typ, "image/") })
	}
	for _, typ := range []string{"image/png", "image/jpeg", "image/bmp", "image/gif", "image/webp"} {
		if !slices.Contains(types, typ) {
			continue
		}
		data, ok := b.run(5, nil, "wl-paste", "--type", typ)
		if !ok || len(data) == 0 {
			return false
		}
		if typ == "image/png" {
			return os.WriteFile(path, data, 0644) == nil
		}
		return b.convert(data, path)
	}
	return false
}

func (b backend) mac(path string) bool {
	if path != "" && b.available("pngpaste") {
		if _, ok := b.run(3, nil, "pngpaste", path); ok && nonempty(path) {
			return true
		}
		_ = os.Remove(path)
	}
	if !b.available("osascript") {
		return false
	}
	info, ok := b.run(3, nil, "osascript", "-e", "clipboard info")
	if !ok {
		return false
	}
	if strings.Contains(string(info), "«class PNGf»") || strings.Contains(string(info), "«class TIFF»") {
		if path == "" {
			return true
		}
		// Pass the destination via argv, never as part of an AppleScript program.
		script := `on run argv
  set imgData to the clipboard as «class PNGf»
  set f to open for access POSIX file (item 1 of argv) with write permission
  try
    set eof f to 0
    write imgData to f
    close access f
  on error
    close access f
    return "fail"
  end try
end run`
		out, ok := b.run(5, nil, "osascript", "-e", script, path)
		return ok && !bytes.Contains(out, []byte("fail")) && nonempty(path)
	}
	if !strings.Contains(string(info), "«class furl»") {
		return false
	}
	src, ok := b.run(3, nil, "osascript", "-e", "POSIX path of (the clipboard as «class furl»)")
	name := strings.TrimSpace(string(src))
	if !ok || !slices.Contains([]string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tiff", ".tif"}, strings.ToLower(filepath.Ext(name))) {
		return false
	}
	st, err := os.Stat(name)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	if path == "" {
		return true
	}
	if st.Size() > 128<<20 {
		return false
	}
	data, err := os.ReadFile(name)
	return err == nil && b.convert(data, path)
}

func (b backend) convert(data []byte, path string) bool {
	if MIME(data) == "image/png" {
		return os.WriteFile(path, data, 0644) == nil
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
		if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > (64<<20)/cfg.Height {
			return false
		}
		if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			var encoded bytes.Buffer
			if png.Encode(&encoded, img) == nil {
				return os.WriteFile(path, encoded.Bytes(), 0644) == nil
			}
		}
	}
	if !b.available("convert") {
		return false
	}
	// The extractor is fed an image MIME, never an executable or document.
	if MIME(data) == "application/octet-stream" {
		return false
	}
	out, ok := b.run(5, data, "convert", "-", "png:-")
	return ok && MIME(out) == "image/png" && os.WriteFile(path, out, 0644) == nil
}

const fileDrop = `try {
$files = Get-Clipboard -Format FileDropList -ErrorAction Stop;
$exts = @('.bmp','.gif','.jpeg','.jpg','.png','.tif','.tiff','.webp');
$hit = $files | Where-Object { $exts -contains ([System.IO.Path]::GetExtension($_).ToLowerInvariant()) } | Select-Object -First 1;
`

var windowsStrategies = [][2]string{
	{"Add-Type -AssemblyName System.Windows.Forms;[System.Windows.Forms.Clipboard]::ContainsImage()", `Add-Type -AssemblyName System.Windows.Forms;
Add-Type -AssemblyName System.Drawing;
$img = [System.Windows.Forms.Clipboard]::GetImage();
if ($null -eq $img) { exit 1 }
$ms = New-Object System.IO.MemoryStream;
$img.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png);
[System.Convert]::ToBase64String($ms.ToArray())`},
	{`try { $img = Get-Clipboard -Format Image -ErrorAction Stop; if ($null -ne $img) { 'True' } else { 'False' } } catch { 'False' }`,
		`try {
Add-Type -AssemblyName System.Drawing;
Add-Type -AssemblyName PresentationCore;
Add-Type -AssemblyName WindowsBase;
$img = Get-Clipboard -Format Image -ErrorAction Stop;
if ($null -eq $img) { exit 1 }
$ms = New-Object System.IO.MemoryStream;
if ($img -is [System.Drawing.Image]) {
  $img.Save($ms, [System.Drawing.Imaging.ImageFormat]::Png)
} elseif ($img -is [System.Windows.Media.Imaging.BitmapSource]) {
  $enc = New-Object System.Windows.Media.Imaging.PngBitmapEncoder;
  $enc.Frames.Add([System.Windows.Media.Imaging.BitmapFrame]::Create($img));
  $enc.Save($ms)
} else { exit 2 }
[System.Convert]::ToBase64String($ms.ToArray())
} catch { exit 1 }`},
	{fileDrop + `if ($null -ne $hit) { 'True' } else { 'False' }} catch { 'False' }`, fileDrop + `if ($null -eq $hit) { exit 1 }
[System.Convert]::ToBase64String([System.IO.File]::ReadAllBytes($hit))
} catch { exit 1 }`},
}

func (b backend) powerShell(exe, path string) bool {
	seconds, column := 15, 1
	if path == "" {
		seconds, column = 5, 0
		if b.wsl {
			seconds = 8
		}
	}
	for _, strategy := range windowsStrategies {
		output, ok := b.run(seconds, nil, exe, "-NoProfile", "-NonInteractive", "-Command", strategy[column])
		if !ok {
			continue
		}
		if path == "" {
			if bytes.Contains(output, []byte("True")) {
				return true
			}
		} else if data, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(string(output))); err == nil && len(data) > 0 && os.WriteFile(path, data, 0644) == nil {
			return true
		}
	}
	return false
}
