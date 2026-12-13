package computeruse

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

const (
	MaxVisibleElements        = 100
	MaxSummaryElements        = 40
	MaxElementLabelChars      = 120
	MinProviderImageDimension = 8
	MaxCacheFiles             = 20
)

type MultimodalResult struct {
	Multimodal   bool             `json:"_multimodal,omitempty"`
	Content      []map[string]any `json:"content,omitempty"`
	TextSummary  string           `json:"text_summary"`
	Meta         map[string]any   `json:"meta,omitempty"`
	ActionResult map[string]any   `json:"action_result,omitempty"`
}

type captureView struct {
	capture        Capture
	visible        []Element
	total          int
	width, height  int
	truncated      int
	boundsScale    float64
	boundsNote     string
	axCapped       int
	elementsFile   string
	screenshotPath string
	imageOmitted   bool
	hasImage       bool
}

var cacheMu sync.Mutex
var screenshotStates = map[string]screenshotState{}

type screenshotState struct {
	digest string
	target string
	streak int
}

func cacheDir(profileHome, subdir string) (string, error) {
	if profileHome == "" {
		profileHome = home.Dir()
	}
	dir := filepath.Join(profileHome, "cache", subdir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", os.ErrPermission
	}
	if err := os.Chmod(resolved, 0700); err != nil {
		return "", err
	}
	return resolved, nil
}

func writePrivate(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

func pruneCache(dir, pattern string, cap int) {
	matches, _ := filepath.Glob(filepath.Join(dir, pattern))
	sort.Slice(matches, func(i, j int) bool {
		left, _ := os.Stat(matches[i])
		right, _ := os.Stat(matches[j])
		if left == nil || right == nil {
			return matches[i] < matches[j]
		}
		return left.ModTime().Before(right.ModTime())
	})
	for _, path := range matches[:max(0, len(matches)-cap+1)] {
		_ = os.Remove(path)
	}
}

func persistCapture(profileHome string, capture Capture) string {
	if capture.Base64 == "" || capture.Mode == "ax" {
		return ""
	}
	data, err := base64.StdEncoding.DecodeString(capture.Base64)
	if err != nil {
		return ""
	}
	dir, err := cacheDir(profileHome, "images")
	if err != nil {
		return ""
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	pruneCache(dir, "computer_use_*.*", MaxCacheFiles)
	extension := ".png"
	if strings.EqualFold(capture.MIME, "image/jpeg") {
		extension = ".jpg"
	}
	path := filepath.Join(dir, fmt.Sprintf("computer_use_%s%s", randomHex(12), extension))
	if writePrivate(path, data) != nil {
		return ""
	}
	return path
}

func spillElements(profileHome string, capture Capture) string {
	dir, err := cacheDir(profileHome, "computer_use")
	if err != nil {
		return ""
	}
	elements := make([]map[string]any, 0, len(capture.Elements))
	for _, element := range capture.Elements {
		elements = append(elements, elementPayload(element))
	}
	payload := map[string]any{"app": capture.App, "window_title": capture.WindowTitle, "total_elements": len(capture.Elements), "elements": elements}
	data, err := json.MarshalIndent(payload, "", " ")
	if err != nil {
		return ""
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	pruneCache(dir, "elements_*.json", MaxCacheFiles)
	path := filepath.Join(dir, fmt.Sprintf("elements_%s.json", randomHex(12)))
	if writePrivate(path, data) != nil {
		return ""
	}
	return path
}

func elementPayload(element Element) map[string]any {
	label := []rune(element.Label)
	truncated := len(label) > MaxElementLabelChars
	if truncated {
		label = label[:MaxElementLabelChars]
	}
	unknown := element.Bounds == [4]int{}
	var bounds any
	if !unknown {
		bounds = element.Bounds
	}
	payload := map[string]any{"index": element.Index, "role": element.Role, "label": string(label), "bounds": bounds, "app": element.App}
	if truncated {
		payload["label_truncated"] = true
	}
	return payload
}

func formatElements(elements []Element) []string {
	lines := []string{}
	for _, element := range elements[:min(len(elements), MaxSummaryElements)] {
		label := strings.ReplaceAll(element.Label, "\n", " ")
		labelRunes := []rune(label)
		if len(labelRunes) > 60 {
			label = string(labelRunes[:60])
		}
		where := "@ bounds-unknown (click by element index)"
		if element.Bounds != [4]int{} {
			where = fmt.Sprintf("@ %v", element.Bounds)
		}
		if element.App != "" {
			where += " [" + element.App + "]"
		}
		lines = append(lines, fmt.Sprintf("  #%d %s %q %s", element.Index, element.Role, label, where))
	}
	if len(elements) > MaxSummaryElements {
		lines = append(lines, fmt.Sprintf("  ... +%d more (call capture with app= to narrow)", len(elements)-MaxSummaryElements))
	}
	return lines
}

func captureDigest(capture Capture) string {
	sum := sha256.Sum256([]byte(capture.MIME + ":" + capture.Base64))
	return hex.EncodeToString(sum[:])
}

func resetScreenshotDedup(sessionID string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if sessionID == "" {
		screenshotStates = map[string]screenshotState{}
	} else {
		delete(screenshotStates, sessionID)
	}
}

// ResetScreenshotDedup clears the session's frame history at a conversation
// boundary so a later resumed turn receives pixels again.
func ResetScreenshotDedup(sessionID string) {
	resetScreenshotDedup(sessionID)
}

func unchangedScreenshot(sessionID string, capture Capture) bool {
	if sessionID == "" {
		return false
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	state := screenshotStates[sessionID]
	digest := captureDigest(capture)
	target := capture.App + "\x00" + capture.WindowTitle
	if state.digest == digest && state.target == target && state.streak < 2 {
		state.streak++
		screenshotStates[sessionID] = state
		return true
	}
	screenshotStates[sessionID] = screenshotState{digest: digest, target: target}
	return false
}

func makeCaptureView(profileHome string, capture Capture) captureView {
	visible := capture.Elements
	if len(visible) > MaxVisibleElements {
		visible = visible[:MaxVisibleElements]
	}
	view := captureView{capture: capture, visible: visible, total: len(capture.Elements), width: capture.Width, height: capture.Height, truncated: len(capture.Elements) - len(visible)}
	if width, height := resultImageDimensions(capture.Base64); width > 0 && height > 0 {
		view.width, view.height = width, height
	}
	if view.width > 0 && view.height > 0 {
		maxX, maxY := 0, 0
		for _, element := range view.visible {
			maxX = max(maxX, element.Bounds[0]+element.Bounds[2])
			maxY = max(maxY, element.Bounds[1]+element.Bounds[3])
		}
		if float64(maxX) > float64(view.width)*1.05 || float64(maxY) > float64(view.height)*1.05 {
			view.boundsScale = max(float64(maxX)/float64(view.width), float64(maxY)/float64(view.height))
			view.boundsNote = fmt.Sprintf("element bounds are in native desktop coordinates (extend to ~%dx%d), NOT screenshot pixels (%dx%d). coordinate= clicks expect the native space — derive click points from element bounds, or scale screenshot positions up accordingly", maxX, maxY, view.width, view.height)
		}
	}
	lostDetail := view.truncated > 0
	for _, element := range view.visible {
		if len([]rune(element.Label)) > MaxElementLabelChars {
			lostDetail = true
			break
		}
	}
	if lostDetail {
		view.elementsFile = spillElements(profileHome, capture)
	}
	if capture.AXMaxElements > 0 && len(capture.Elements) >= capture.AXMaxElements {
		view.axCapped = capture.AXMaxElements
	}
	if capture.HasImage() {
		if view.width > 0 && view.height > 0 && min(view.width, view.height) < MinProviderImageDimension {
			view.imageOmitted = true
		} else {
			view.hasImage = true
			view.screenshotPath = persistCapture(profileHome, capture)
		}
	}
	return view
}

func captureSummary(view captureView) string {
	lines := []string{fmt.Sprintf("capture mode=%s %dx%d", view.capture.Mode, view.width, view.height)}
	if view.capture.App != "" {
		lines[0] += " app=" + view.capture.App
	}
	if view.capture.WindowTitle != "" {
		lines[0] += fmt.Sprintf(" window=%q", view.capture.WindowTitle)
	}
	lines = append(lines, fmt.Sprintf("%d interactable element(s):", view.total))
	if view.boundsNote != "" {
		lines = append(lines, fmt.Sprintf("  (%s; estimated scale ~%.2fx)", view.boundsNote, view.boundsScale))
	}
	if view.screenshotPath != "" {
		lines = append(lines, "  (shareable screenshot saved to "+view.screenshotPath+")")
	}
	if view.capture.Note != "" {
		lines = append(lines, "  ("+view.capture.Note+")")
	}
	if view.elementsFile != "" {
		fullness := "full "
		if view.axCapped > 0 {
			fullness = ""
		}
		lines = append(lines, "  ("+fullness+"element tree with untruncated labels saved to "+view.elementsFile+" — read_file/search_files it if you need dropped label text or elements beyond the cap)")
	}
	if view.axCapped > 0 {
		lines = append(lines, fmt.Sprintf("  (accessibility walk capped at %d elements; pass app= to narrow)", view.axCapped))
	}
	lines = append(lines, formatElements(view.visible)...)
	if view.imageOmitted {
		lines = append(lines, fmt.Sprintf("  (screenshot omitted: %dx%d is below the %dx%d provider minimum)", view.width, view.height, MinProviderImageDimension, MinProviderImageDimension))
	}
	return strings.Join(lines, "\n")
}

func capturePayload(view captureView, summary string, extra map[string]any) string {
	payload := map[string]any{
		"mode": view.capture.Mode, "width": view.width, "height": view.height,
		"app": view.capture.App, "window_title": view.capture.WindowTitle,
		"elements": elementPayloads(view.visible), "total_elements": view.total, "summary": summary,
	}
	for key, value := range extra {
		payload[key] = value
	}
	if view.truncated > 0 {
		payload["truncated_elements"] = view.truncated
	}
	if view.elementsFile != "" {
		payload["elements_file"] = view.elementsFile
	}
	if view.screenshotPath != "" {
		payload["screenshot_path"] = view.screenshotPath
	}
	if view.boundsScale > 0 {
		payload["bounds_scale"] = view.boundsScale
	}
	data, _ := json.Marshal(payload)
	return string(data)
}

func elementPayloads(elements []Element) []map[string]any {
	out := make([]map[string]any, 0, len(elements))
	for _, element := range elements {
		out = append(out, elementPayload(element))
	}
	return out
}

func CaptureResponse(profileHome, sessionID string, capture Capture) MultimodalResult {
	view := makeCaptureView(profileHome, capture)
	summary := captureSummary(view)
	extra := map[string]any{}
	if view.hasImage && unchangedScreenshot(sessionID, capture) {
		summary += "\n  (screen unchanged since the previous capture — image omitted to save context; the previous capture's screenshot/analysis still shows the current state. Element indices below are fresh and remain the preferred way to act.)"
		extra["screen_unchanged"] = true
		view.hasImage = false
	}
	meta := map[string]any{"mode": capture.Mode, "width": view.width, "height": view.height, "elements": view.total, "png_bytes": capture.Bytes}
	if view.screenshotPath != "" {
		meta["screenshot_path"] = view.screenshotPath
	}
	if view.elementsFile != "" {
		meta["elements_file"] = view.elementsFile
	}
	if view.boundsScale > 0 {
		meta["bounds_scale"] = view.boundsScale
	}
	if view.hasImage {
		return MultimodalResult{
			Multimodal: true,
			Content: []map[string]any{
				{"type": "text", "text": summary},
				{"type": "image_url", "image_url": map[string]any{"url": "data:" + capture.MIME + ";base64," + capture.Base64}},
			},
			TextSummary: summary,
			Meta:        meta,
		}
	}
	if view.truncated > 0 {
		summary += fmt.Sprintf("\n  (response truncated to %d of %d elements; the full tree is in elements_file — read_file/search_files it, or pass app= to narrow scope)", len(view.visible), view.total)
	}
	return MultimodalResult{TextSummary: capturePayload(view, summary, extra)}
}

func TextCaptureResponse(profileHome string, capture Capture) string {
	view := makeCaptureView(profileHome, capture)
	return capturePayload(view, captureSummary(view), map[string]any{})
}
