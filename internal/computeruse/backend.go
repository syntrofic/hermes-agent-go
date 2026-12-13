package computeruse

import (
	"context"
	"encoding/base64"
	"fmt"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/mcp"
)

var fullScreenApps = map[string]bool{"screen": true, "fullscreen": true, "full screen": true, "all": true}
var desktopApps = map[string]bool{"desktop": true}
var desktopWindowNames = []string{"progman", "workerw", "program manager", "shell_traywnd", "taskbar", "finder", "desktop", "dock"}
var desktopBackdropNames = []string{"progman", "workerw", "program manager", "finder", "desktop"}

func isDesktopWindow(window Window, names []string) bool {
	text := strings.ToLower(window.AppName + " " + window.Title)
	for _, name := range names {
		if strings.Contains(text, name) {
			return true
		}
	}
	return false
}

func isRealAppWindow(window Window) bool {
	title := strings.ToLower(window.Title)
	for _, prefix := range []string{"@!", "desktop", "gnome-shell"} {
		if strings.HasPrefix(title, prefix) {
			return false
		}
	}
	return true
}

func zIndexInformative(windows []Window) bool {
	if len(windows) < 2 {
		return true
	}
	for _, window := range windows[1:] {
		if window.ZIndex != windows[0].ZIndex {
			return true
		}
	}
	return false
}

func linuxActiveWindowID(env map[string]string) int {
	if runtime.GOOS != "linux" || env["DISPLAY"] == "" {
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result := procRun(ctx, []string{"xprop", "-root", "_NET_ACTIVE_WINDOW"}, env)
	if result.ExitCode != 0 {
		return 0
	}
	match := regexp.MustCompile(`window id # (0x[0-9a-fA-F]+)`).FindStringSubmatch(string(result.Stdout))
	if len(match) != 2 {
		match = regexp.MustCompile(`(0x[0-9a-fA-F]+)`).FindStringSubmatch(string(result.Stdout))
	}
	if len(match) != 2 {
		return 0
	}
	var id uint64
	if _, err := fmt.Sscanf(match[1], "0x%x", &id); err != nil || id == 0 {
		return 0
	}
	return int(id)
}

func selectCaptureTarget(windows []Window, appRequested, exact bool, env map[string]string) Window {
	pool := []Window{}
	for _, window := range windows {
		if !window.OffScreen {
			pool = append(pool, window)
		}
	}
	if len(pool) == 0 {
		pool = windows
	}
	if !exact {
		external := []Window{}
		for _, window := range pool {
			name := strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(window.AppName, " ", ""), "_", ""))
			if name != "cuadriver" {
				external = append(external, window)
			}
		}
		if len(external) > 0 {
			pool = external
		}
	}
	if !exact && !appRequested {
		real := []Window{}
		for _, window := range pool {
			if isRealAppWindow(window) {
				real = append(real, window)
			}
		}
		if len(real) > 0 {
			pool = real
		}
		if !zIndexInformative(pool) {
			if active := linuxActiveWindowID(env); active != 0 {
				for _, window := range pool {
					if window.WindowID == active {
						return window
					}
				}
			}
		}
	}
	return pool[0]
}

func sortedWindows(windows []Window) []Window {
	sort.SliceStable(windows, func(i, j int) bool { return windows[i].ZIndex > windows[j].ZIndex })
	return windows
}

func (b *Backend) ListWindows(ctx context.Context) ([]Window, error) {
	result, err := b.CallTool(ctx, "list_windows", map[string]any{"on_screen_only": true})
	if err != nil {
		return nil, err
	}
	if result.IsError {
		return nil, fmt.Errorf("%s", rawFailure(result))
	}
	windows := sortedWindows(windowsFromResult(result))
	if len(windows) == 0 {
		if fallback, err := b.callCLI(ctx, "list_windows", map[string]any{"on_screen_only": true}); err == nil {
			windows = sortedWindows(windowsFromResult(fallback))
		}
	}
	return windows, nil
}

func (b *Backend) ListApps(ctx context.Context) ([]map[string]any, error) {
	result, err := b.CallTool(ctx, "list_apps", map[string]any{})
	if err != nil {
		return nil, err
	}
	if result.IsError {
		return nil, fmt.Errorf("%s", rawFailure(result))
	}
	return appsFromResult(result), nil
}

func (b *Backend) matchWindows(windows []Window, app string) []Window {
	query := strings.ToLower(strings.TrimSpace(app))
	if query == "" {
		return nil
	}
	exact := []Window{}
	for _, window := range windows {
		if strings.ToLower(strings.TrimSpace(window.AppName)) == query {
			exact = append(exact, window)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	apps, _ := b.ListApps(context.Background())
	exactPIDs, partialPIDs := map[int]bool{}, map[int]bool{}
	for _, item := range apps {
		pid, ok := positiveInt(item["pid"])
		if !ok || item["running"] == false {
			continue
		}
		aliases := []string{}
		for _, key := range []string{"bundle_id", "bundleId", "name", "app_name", "display_name"} {
			if text, ok := item[key].(string); ok && strings.TrimSpace(text) != "" {
				aliases = append(aliases, strings.ToLower(strings.TrimSpace(text)))
			}
		}
		for _, alias := range aliases {
			if alias == query {
				exactPIDs[pid] = true
			} else if strings.Contains(alias, query) {
				partialPIDs[pid] = true
			}
		}
	}
	tiers := [][]Window{{}, {}, {}, {}}
	for _, window := range windows {
		name := strings.ToLower(window.AppName)
		switch {
		case exactPIDs[window.PID]:
			tiers[0] = append(tiers[0], window)
		case strings.Contains(name, query):
			tiers[1] = append(tiers[1], window)
		case partialPIDs[window.PID]:
			tiers[2] = append(tiers[2], window)
		case strings.TrimSpace(name) == "" && strings.Contains(strings.ToLower(window.Title), query):
			tiers[3] = append(tiers[3], window)
		}
	}
	for _, tier := range tiers {
		if len(tier) > 0 {
			return tier
		}
	}
	return nil
}

func (b *Backend) captureWindows(ctx context.Context, app string, pid, windowID *int) ([]Window, error) {
	if pid != nil || windowID != nil {
		if pid == nil || windowID == nil {
			return nil, fmt.Errorf("<capture targeting requires both pid and window_id>")
		}
		if *pid <= 0 || *windowID <= 0 {
			return nil, fmt.Errorf("<capture targeting requires positive integer pid and window_id>")
		}
		return []Window{{AppName: app, PID: *pid, WindowID: *windowID}}, nil
	}
	windows, err := b.ListWindows(ctx)
	if err != nil {
		return nil, err
	}
	if len(windows) == 0 {
		return nil, fmt.Errorf("window discovery returned no windows; run `hermes computer-use doctor` (display reachability, AX capability)")
	}
	if app == "" {
		return windows, nil
	}
	if desktopApps[strings.ToLower(strings.TrimSpace(app))] {
		matches := []Window{}
		for _, window := range windows {
			if isDesktopWindow(window, desktopWindowNames) {
				matches = append(matches, window)
			}
		}
		sort.SliceStable(matches, func(i, j int) bool {
			return isDesktopWindow(matches[i], desktopBackdropNames) && !isDesktopWindow(matches[j], desktopBackdropNames)
		})
		if len(matches) == 0 {
			return nil, fmt.Errorf("<no desktop/shell window found for app=%q; call list_apps or capture(app='<AppName>')>", app)
		}
		return matches, nil
	}
	matches := b.matchWindows(windows, app)
	if len(matches) == 0 {
		return nil, fmt.Errorf("<no on-screen window matched app=%q; call list_apps to see available app names or bundle IDs>", app)
	}
	return matches, nil
}

func (b *Backend) windowStateArgs() map[string]any {
	args := map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "session": b.id}
	if b.settings.AXMaxElements > 0 {
		args["max_elements"] = b.settings.AXMaxElements
	}
	if b.supportsInputValue("get_window_state", "tree_format", "elements") {
		args["tree_format"] = "elements"
	}
	return args
}

func (b *Backend) supportsInputValue(tool, property string, value any) bool {
	if !b.supportsProperty(tool, property) {
		return false
	}
	schema := b.schemas[tool]["properties"].(map[string]any)
	definition := schema[property]
	if enum, ok := definition.(map[string]any)["enum"].([]any); ok {
		for _, item := range enum {
			if item == value {
				return true
			}
		}
		return false
	}
	encoded, _ := jsonMarshal(value)
	return encoded != ""
}

func (b *Backend) Capture(ctx context.Context, mode, app string, pid, windowID *int) (Capture, error) {
	if mode == "" {
		mode = "som"
	}
	if mode != "som" && mode != "vision" && mode != "ax" {
		return Capture{}, fmt.Errorf("bad mode %q; use som|vision|ax", mode)
	}
	if !appRequestedExact(app, pid, windowID) && fullScreenApps[strings.ToLower(strings.TrimSpace(app))] {
		return b.captureFullScreen(ctx)
	}
	windows, err := b.captureWindows(ctx, app, pid, windowID)
	if err != nil {
		b.clearTarget()
		return Capture{Mode: mode, WindowTitle: err.Error()}, nil
	}
	exact := pid != nil && windowID != nil
	target := selectCaptureTarget(windows, app != "", exact, DriverChildEnv(b.profileHome, b.settings))
	b.setTarget(target, app)
	var encoded, mime, title string
	var elements []Element
	if mode == "vision" && b.hasTool("screenshot") {
		result, err := b.CallTool(ctx, "screenshot", map[string]any{"window_id": b.activeWindowID, "format": "jpeg", "quality": 85, "session": b.id})
		if err == nil && !result.IsError {
			encoded, mime = rawImage(result)
		}
	}
	if encoded == "" {
		result, err := b.CallTool(ctx, "get_window_state", b.windowStateArgs())
		if err != nil {
			b.clearTarget()
			return Capture{}, err
		}
		if result.IsError {
			b.clearTarget()
			return Capture{}, fmt.Errorf("cua-driver get_window_state failed: %s", rawFailure(result))
		}
		encoded, mime = rawImage(result)
		if mode != "vision" {
			elements, title = elementsFromResult(result)
		} else if result.StructuredContent != nil {
			title = stringField(result.StructuredContent, "window_title")
		}
		if encoded == "" && len(elements) == 0 {
			if fallback, err := b.callCLI(ctx, "get_window_state", b.windowStateArgs()); err == nil && !fallback.IsError {
				encoded, mime = rawImage(fallback)
				if mode != "vision" {
					elements, title = elementsFromResult(fallback)
				}
			}
		}
	}
	capture := Capture{Mode: mode, Base64: encoded, MIME: mime, Elements: elements, App: target.AppName, WindowTitle: title, AXMaxElements: b.settings.AXMaxElements}
	if capture.App == "" {
		capture.App = app
	}
	if encoded != "" {
		raw, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			return Capture{}, fmt.Errorf("invalid cua-driver screenshot encoding")
		}
		capture.Bytes = len(raw)
		capture.Width, capture.Height = resultImageDimensions(encoded)
	}
	for _, element := range elements {
		if element.ElementToken != "" {
			b.snapshotTokens[element.Index] = element.ElementToken
		}
	}
	return capture, nil
}

func appRequestedExact(app string, pid, windowID *int) bool {
	return pid != nil || windowID != nil
}

func (b *Backend) captureFullScreen(ctx context.Context) (Capture, error) {
	b.clearTarget()
	previous := ""
	if result, err := b.CallTool(ctx, "get_config", map[string]any{}); err == nil && result.StructuredContent != nil {
		previous, _ = result.StructuredContent["capture_scope"].(string)
	}
	if previous != "desktop" {
		_, _ = b.CallTool(ctx, "set_config", map[string]any{"key": "capture_scope", "value": "desktop"})
	}
	result, err := b.CallTool(ctx, "get_desktop_state", map[string]any{})
	if previous != "" && previous != "desktop" {
		_, _ = b.CallTool(ctx, "set_config", map[string]any{"key": "capture_scope", "value": previous})
	}
	if err != nil {
		return Capture{}, err
	}
	if result.IsError {
		return Capture{}, fmt.Errorf("cua-driver get_desktop_state failed: %s", rawFailure(result))
	}
	encoded, mime := rawImage(result)
	if encoded == "" {
		return Capture{}, fmt.Errorf("<get_desktop_state returned no image; try capture(app='<AppName>') for a specific window>")
	}
	width, height := 0, 0
	if result.StructuredContent != nil {
		width, _ = intField(result.StructuredContent, "screenshot_width")
		height, _ = intField(result.StructuredContent, "screenshot_height")
		if width == 0 {
			width, _ = intField(result.StructuredContent, "screen_width")
		}
		if height == 0 {
			height, _ = intField(result.StructuredContent, "screen_height")
		}
	}
	if decodedWidth, decodedHeight := resultImageDimensions(encoded); decodedWidth > 0 && decodedHeight > 0 {
		width, height = decodedWidth, decodedHeight
	}
	return Capture{Mode: "vision", Width: width, Height: height, Base64: encoded, MIME: mime, App: "screen", WindowTitle: "Full screen (composited)", Note: "full-screen capture has no interactable elements; to act on what you see, call capture(app='<AppName>') for that app's clickable element list, or capture(app='desktop') for the desktop shell (wallpaper icons / taskbar) with elements"}, nil
}

func (b *Backend) FocusApp(ctx context.Context, app string, raise bool) ActionResult {
	windows, err := b.ListWindows(ctx)
	if err != nil {
		b.clearTarget()
		return ActionResult{OK: false, Action: "focus_app", Message: err.Error()}
	}
	matches := b.matchWindows(windows, app)
	if len(matches) == 0 {
		b.clearTarget()
		return ActionResult{OK: false, Action: "focus_app", Message: fmt.Sprintf("No on-screen window found for app '%s'.", app)}
	}
	b.setTarget(matches[0], app)
	if !raise {
		return ActionResult{OK: true, Action: "focus_app", Message: fmt.Sprintf("Targeted %s (pid %d, window %d) without raising window.", b.lastApp, b.activePID, b.activeWindowID)}
	}
	if !b.hasTool("bring_to_front") {
		return ActionResult{OK: false, Action: "focus_app", Code: "bring_to_front_unsupported", Message: "The connected cua-driver does not advertise the standalone bring_to_front tool."}
	}
	focused := b.action("bring_to_front", map[string]any{"pid": b.activePID, "window_id": b.activeWindowID}, false)
	focused.Action = "focus_app"
	if focused.Meta == nil {
		focused.Meta = map[string]any{}
	}
	focused.Meta["target_selected"] = true
	return focused
}

func (b *Backend) Click(element *int, x, y *int, button string, count int, modifiers []string, delivery string, bringToFront bool) ActionResult {
	if b.activePID == 0 {
		return ActionResult{OK: false, Action: "click", Message: "No active window — call capture() first."}
	}
	if button == "" {
		button = "left"
	}
	if button != "left" && button != "right" && button != "middle" {
		return ActionResult{OK: false, Action: "click", Message: "unknown button — expected left, right, middle."}
	}
	name := "click"
	if count == 2 {
		name = "double_click"
	}
	args := map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "button": button}
	if element != nil {
		args["element_index"] = *element
	} else if x != nil && y != nil {
		args["x"], args["y"] = *x, *y
	} else {
		return ActionResult{OK: false, Action: name, Message: "click requires element= or x/y."}
	}
	if len(modifiers) > 0 {
		args["modifier"] = modifiers
	}
	return b.inputAction(name, args, delivery, bringToFront)
}

func (b *Backend) Drag(fromElement, toElement *int, fromX, fromY, toX, toY *int, button string, modifiers []string, delivery string, bringToFront bool) ActionResult {
	if b.activePID == 0 {
		return ActionResult{OK: false, Action: "drag", Message: "No active window — call capture() first."}
	}
	args := map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "button": button}
	if fromElement != nil && toElement != nil {
		args["from_element"], args["to_element"] = *fromElement, *toElement
	} else if fromX != nil && fromY != nil && toX != nil && toY != nil {
		args["from_x"], args["from_y"], args["to_x"], args["to_y"] = *fromX, *fromY, *toX, *toY
	} else {
		return ActionResult{OK: false, Action: "drag", Message: "drag requires from_coordinate/to_coordinate or from_element/to_element"}
	}
	if len(modifiers) > 0 {
		args["modifier"] = modifiers
	}
	return b.inputAction("drag", args, delivery, bringToFront)
}

func (b *Backend) Scroll(element *int, x, y *int, direction string, amount int, modifiers []string, delivery string, bringToFront bool) ActionResult {
	if b.activePID == 0 {
		return ActionResult{OK: false, Action: "scroll", Message: "No active window — call capture() first."}
	}
	if direction != "up" && direction != "down" && direction != "left" && direction != "right" {
		return ActionResult{OK: false, Action: "scroll", Message: "unknown scroll direction"}
	}
	args := map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "direction": direction, "amount": max(1, min(50, amount))}
	if element != nil {
		args["element_index"] = *element
	} else if x != nil || y != nil {
		if b.supportsProperty("scroll", "x") && x != nil {
			args["x"] = *x
		}
		if b.supportsProperty("scroll", "y") && y != nil {
			args["y"] = *y
		}
	}
	if len(modifiers) > 0 {
		args["modifier"] = modifiers
	}
	return b.inputAction("scroll", args, delivery, bringToFront)
}

func (b *Backend) TypeText(text, delivery string, bringToFront bool) ActionResult {
	if b.activePID == 0 || b.activeWindowID == 0 {
		return ActionResult{OK: false, Action: "type", Message: "No active window — call capture() first."}
	}
	return b.inputAction("type_text", map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "text": text}, delivery, bringToFront)
}

func (b *Backend) Key(keys, delivery string, bringToFront bool) ActionResult {
	if b.activePID == 0 || b.activeWindowID == 0 {
		return ActionResult{OK: false, Action: "key", Message: "No active window — call capture() first."}
	}
	key, modifiers := parseKeyCombo(keys)
	if key == "" {
		return ActionResult{OK: false, Action: "key", Message: fmt.Sprintf("Could not parse key from '%s'.", keys)}
	}
	args := map[string]any{"pid": b.activePID, "window_id": b.activeWindowID}
	name := "press_key"
	if len(modifiers) > 0 {
		name = "hotkey"
		args["keys"] = append(modifiers, key)
	} else {
		args["key"] = key
	}
	return b.inputAction(name, args, delivery, bringToFront)
}

func (b *Backend) SetValue(value string, element *int) ActionResult {
	if b.activePID == 0 || b.activeWindowID == 0 {
		return ActionResult{OK: false, Action: "set_value", Message: "No active window — call capture() first."}
	}
	if element == nil {
		return ActionResult{OK: false, Action: "set_value", Message: "set_value requires element= (element index)."}
	}
	return b.action("set_value", map[string]any{"pid": b.activePID, "window_id": b.activeWindowID, "element_index": *element, "value": value}, true)
}

func (b *Backend) Wait(ctx context.Context, seconds float64) error {
	if seconds < 0 {
		seconds = 0
	}
	seconds = min(seconds, 30)
	timer := time.NewTimer(time.Duration(seconds * float64(time.Second)))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// callCLI is the narrow retry path for read captures that can be repeated
// safely. Input mutations are never sent through it.
func (b *Backend) callCLI(ctx context.Context, name string, args map[string]any) (mcp.CallToolRawResult, error) {
	args = copyMap(args)
	encoded, err := jsonMarshal(args)
	if err != nil {
		return mcp.CallToolRawResult{}, err
	}
	argv := []string{b.driver, "call", name, encoded}
	env := DriverChildEnv(b.profileHome, b.settings)
	if b.daemon != nil {
		argv = append(argv, "--socket", b.daemon.socket)
	}
	runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command := exec.CommandContext(runCtx, argv[0], argv[1:]...)
	command.Env = envList(env)
	output, err := command.Output()
	if err != nil {
		return mcp.CallToolRawResult{}, err
	}
	start := len(output)
	for i, char := range output {
		if char == '{' || char == '[' {
			start = i
			break
		}
	}
	if start == len(output) {
		return mcp.CallToolRawResult{}, fmt.Errorf("cua-driver CLI fallback for %s returned no JSON", name)
	}
	var parsed map[string]any
	if err := jsonUnmarshal(output[start:], &parsed); err != nil {
		return mcp.CallToolRawResult{}, err
	}
	result := mcp.CallToolRawResult{IsError: parsed["isError"] == true || parsed["is_error"] == true}
	if value, ok := parsed["tree_markdown"].(string); ok {
		result.Content = append(result.Content, mcp.ContentPart{Type: "text", Text: value})
	}
	if value, ok := parsed["screenshot_png_b64"].(string); ok && value != "" {
		result.StructuredContent = map[string]any{"screenshot_png_b64": value}
	} else {
		result.StructuredContent = parsed
	}
	return result, nil
}
