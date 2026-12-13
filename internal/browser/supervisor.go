package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

const (
	DialogMustRespond      = "must_respond"
	DialogAutoDismiss      = "auto_dismiss"
	DialogAutoAccept       = "auto_accept"
	DefaultDialogTimeout   = 300 * time.Second
	RecentDialogsMax       = 20
	frameTreeMaxEntries    = 30
	frameTreeMaxOOPIFDepth = 2
	dialogBridgeHost       = "hermes-dialog-bridge.invalid"
)

var ErrSessionChanged = errors.New("the page session changed since it was validated")
var ErrDocumentChanged = errors.New("the page navigated or moved since it was checked")

type SupervisorOptions struct {
	Policy        string
	DialogTimeout time.Duration
}

type PendingDialog struct {
	ID              string  `json:"id"`
	Type            string  `json:"type"`
	Message         string  `json:"message"`
	DefaultPrompt   string  `json:"default_prompt"`
	OpenedAt        float64 `json:"opened_at"`
	FrameID         string  `json:"frame_id,omitempty"`
	sessionID       string
	bridgeRequestID string
}

type DialogRecord struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Message  string  `json:"message"`
	OpenedAt float64 `json:"opened_at"`
	ClosedAt float64 `json:"closed_at"`
	ClosedBy string  `json:"closed_by"`
	FrameID  string  `json:"frame_id,omitempty"`
}

type FrameInfo struct {
	FrameID       string `json:"frame_id"`
	URL           string `json:"url"`
	Origin        string `json:"origin"`
	ParentFrameID string `json:"parent_frame_id,omitempty"`
	OOPIF         bool   `json:"is_oopif"`
	SessionID     string `json:"session_id,omitempty"`
	Name          string `json:"name,omitempty"`
}

type Snapshot struct {
	Pending   []PendingDialog `json:"pending_dialogs"`
	Recent    []DialogRecord  `json:"recent_dialogs,omitempty"`
	FrameTree map[string]any  `json:"frame_tree"`
	Active    bool            `json:"-"`
	TaskID    string          `json:"-"`
}

// Supervisor keeps one CDP socket and the page/frame/dialog state for a task.
type Supervisor struct {
	taskID        string
	endpoint      string
	policy        string
	dialogTimeout time.Duration
	conn          *Conn
	connMu        sync.RWMutex
	mu            sync.Mutex
	active        bool
	pageSession   string
	pageTarget    string
	drivenTarget  string
	frames        map[string]FrameInfo
	documents     map[string]int
	pending       map[string]PendingDialog
	recent        []DialogRecord
	dialogSeq     int
	watchdogs     map[string]*time.Timer
	stop          chan struct{}
	done          chan struct{}
	stopOnce      sync.Once
}

func StartSupervisor(ctx context.Context, taskID, endpoint string, opts SupervisorOptions) (_ *Supervisor, err error) {
	policy := opts.Policy
	if policy == "" {
		policy = DialogMustRespond
	}
	if policy != DialogMustRespond && policy != DialogAutoDismiss && policy != DialogAutoAccept {
		return nil, fmt.Errorf("invalid dialog policy %q", policy)
	}
	timeout := opts.DialogTimeout
	if timeout <= 0 {
		timeout = DefaultDialogTimeout
	}
	ws, err := Resolve(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	s := &Supervisor{taskID: taskID, endpoint: ws, policy: policy, dialogTimeout: timeout,
		frames: map[string]FrameInfo{}, documents: map[string]int{}, pending: map[string]PendingDialog{},
		watchdogs: map[string]*time.Timer{}, stop: make(chan struct{}), done: make(chan struct{})}
	conn, err := Dial(ctx, ws, Options{Timeout: 10 * time.Second, CallTimeout: 10 * time.Second, OnEvent: s.onEvent})
	if err != nil {
		return nil, err
	}
	s.conn = conn
	if err := s.attachInitialPage(ctx); err != nil {
		conn.Close()
		return nil, err
	}
	s.mu.Lock()
	s.active = true
	s.mu.Unlock()
	go s.reconnectLoop()
	return s, nil
}

func (s *Supervisor) TaskID() string   { return s.taskID }
func (s *Supervisor) Endpoint() string { return s.endpoint }
func (s *Supervisor) Active() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active
}

func (s *Supervisor) Done() <-chan struct{} { return s.done }

func (s *Supervisor) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		close(s.stop)
		if conn := s.connection(); conn != nil {
			_ = conn.Close()
		}
		s.mu.Lock()
		for _, timer := range s.watchdogs {
			timer.Stop()
		}
		s.mu.Unlock()
	})
	select {
	case <-s.done:
	case <-time.After(5 * time.Second):
	}
}

func (s *Supervisor) reconnectLoop() {
	defer close(s.done)
	failures, backoff := 0, 500*time.Millisecond
	for {
		select {
		case <-s.stop:
			return
		case <-s.connection().Done():
		}
		s.mu.Lock()
		s.active = false
		s.pageSession, s.pageTarget = "", ""
		s.mu.Unlock()
		s.mu.Lock()
		for _, timer := range s.watchdogs {
			timer.Stop()
		}
		s.watchdogs = map[string]*time.Timer{}
		s.mu.Unlock()
		if failures >= 5 {
			return
		}
		timer := time.NewTimer(backoff)
		select {
		case <-s.stop:
			timer.Stop()
			return
		case <-timer.C:
		}
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		conn, err := Dial(ctx, s.endpoint, Options{Timeout: 10 * time.Second, CallTimeout: 10 * time.Second, OnEvent: s.onEvent})
		if err == nil {
			s.setConnection(conn)
			err = s.attachInitialPage(ctx)
		}
		cancel()
		if err != nil {
			if conn != nil {
				conn.Close()
			}
			failures++
			backoff = min(backoff*2, 10*time.Second)
			continue
		}
		failures, backoff = 0, 500*time.Millisecond
		s.mu.Lock()
		s.active = true
		s.mu.Unlock()
	}
}

func (s *Supervisor) call(ctx context.Context, sessionID, method string, params any, timeout time.Duration) (map[string]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	conn := s.connection()
	if conn == nil {
		return nil, errors.New("CDP supervisor is disconnected")
	}
	return conn.CallSessionTimeout(ctx, sessionID, method, params, timeout)
}

func (s *Supervisor) enablePageDomains(ctx context.Context, sessionID string, timeout time.Duration) error {
	for _, method := range []string{"Page.enable", "Runtime.enable"} {
		if _, err := s.call(ctx, sessionID, method, map[string]any{}, timeout); err != nil {
			return err
		}
	}
	_, err := s.call(ctx, sessionID, "Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": false, "flatten": true}, timeout)
	return err
}

func (s *Supervisor) installDialogBridge(ctx context.Context, sessionID string) {
	quiet := func(method string, params any, timeout time.Duration) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		_, _ = s.call(ctx, sessionID, method, params, timeout)
	}
	quiet("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": dialogBridgeScript, "runImmediately": true}, 5*time.Second)
	quiet("Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "http://" + dialogBridgeHost + "/*", "requestStage": "Request"}}, "handleAuthRequests": false}, 5*time.Second)
	quiet("Runtime.evaluate", map[string]any{"expression": dialogBridgeScript, "returnByValue": true}, 3*time.Second)
}

func (s *Supervisor) attachPage(ctx context.Context, targetID string, timeout time.Duration) (string, error) {
	result, err := s.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": targetID, "flatten": true}, timeout)
	if err != nil {
		return "", err
	}
	sessionID := strMap(result["sessionId"])
	if sessionID == "" {
		return "", errors.New("Target.attachToTarget did not return a sessionId")
	}
	if err := s.enablePageDomains(ctx, sessionID, timeout); err != nil {
		return "", err
	}
	s.installDialogBridge(ctx, sessionID)
	return sessionID, nil
}

func (s *Supervisor) attachInitialPage(ctx context.Context) error {
	conn := s.connection()
	if conn == nil {
		return errors.New("CDP supervisor is disconnected")
	}
	rows, err := conn.Targets(ctx)
	if err != nil {
		return err
	}
	var target map[string]any
	for _, row := range rows {
		if row["type"] == "page" {
			target = row
			break
		}
	}
	if target == nil {
		created, err := s.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, 10*time.Second)
		if err != nil {
			return err
		}
		target = map[string]any{"targetId": created["targetId"], "type": "page", "url": "about:blank"}
	}
	sid, err := s.attachPage(ctx, strMap(target["targetId"]), 10*time.Second)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.pageSession, s.pageTarget = sid, strMap(target["targetId"])
	s.mu.Unlock()
	return nil
}

func (s *Supervisor) onEvent(method string, params map[string]any, sessionID string) {
	ctx := context.Background()
	switch method {
	case "Page.javascriptDialogOpening":
		s.admitDialog(strMap(params["type"]), strMap(params["message"]), strMap(params["defaultPrompt"]), sessionID, strMap(params["frameId"]), "")
	case "Page.javascriptDialogClosed":
		s.mu.Lock()
		var candidate string
		for id, dialog := range s.pending {
			if dialog.sessionID == sessionID && dialog.bridgeRequestID == "" {
				candidate = id
				break
			}
		}
		s.mu.Unlock()
		if candidate != "" {
			s.retireDialog(candidate, "remote")
		}
	case "Fetch.requestPaused":
		requestID := strMap(params["requestId"])
		request, _ := params["request"].(map[string]any)
		rawURL := strMap(request["url"])
		u, err := url.Parse(rawURL)
		if err == nil && strings.EqualFold(u.Hostname(), dialogBridgeHost) {
			query := u.Query()
			s.admitDialog(query.Get("kind"), query.Get("message"), query.Get("default_prompt"), sessionID, strMap(params["frameId"]), requestID)
			return
		}
		if requestID != "" {
			_, _ = s.call(ctx, sessionID, "Fetch.continueRequest", map[string]any{"requestId": requestID}, 3*time.Second)
		}
	case "Page.frameAttached":
		frameID := strMap(params["frameId"])
		if frameID != "" {
			s.mu.Lock()
			s.frames[frameID] = FrameInfo{FrameID: frameID, ParentFrameID: strMap(params["parentFrameId"]), SessionID: sessionID}
			s.mu.Unlock()
		}
	case "Page.frameNavigated":
		frame, _ := params["frame"].(map[string]any)
		frameID := strMap(frame["id"])
		if frameID == "" {
			return
		}
		s.mu.Lock()
		old := s.frames[frameID]
		parent := strMap(frame["parentId"])
		if parent == "" {
			parent = old.ParentFrameID
		}
		s.frames[frameID] = FrameInfo{FrameID: frameID, URL: strMap(frame["url"]), Origin: strMap(frame["securityOrigin"]), ParentFrameID: parent, OOPIF: old.OOPIF, SessionID: old.SessionID, Name: strMap(frame["name"])}
		if sessionID != "" && parent == "" {
			s.documents[sessionID]++
		}
		s.mu.Unlock()
	case "Page.frameDetached":
		if strings.EqualFold(strMap(params["reason"]), "swap") {
			return
		}
		frameID := strMap(params["frameId"])
		s.mu.Lock()
		old := s.frames[frameID]
		if !old.OOPIF || old.SessionID == "" {
			delete(s.frames, frameID)
		}
		s.mu.Unlock()
	case "Target.attachedToTarget":
		info, _ := params["targetInfo"].(map[string]any)
		sid, kind := strMap(params["sessionId"]), strMap(info["type"])
		if sid == "" || kind != "iframe" && kind != "worker" {
			return
		}
		if kind == "iframe" {
			targetID := strMap(info["targetId"])
			s.mu.Lock()
			old := s.frames[targetID]
			s.frames[targetID] = FrameInfo{FrameID: targetID, URL: strMap(info["url"]), OOPIF: true, SessionID: sid, ParentFrameID: old.ParentFrameID, Name: strMap(info["title"])}
			s.mu.Unlock()
		}
		go s.enableChild(ctx, sid)
	case "Target.detachedFromTarget":
		sid := strMap(params["sessionId"])
		s.mu.Lock()
		for id, frame := range s.frames {
			if frame.SessionID == sid {
				frame.SessionID = ""
				s.frames[id] = frame
			}
		}
		s.mu.Unlock()
	}
}

func (s *Supervisor) enableChild(ctx context.Context, sessionID string) {
	callCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_ = s.enablePageDomains(callCtx, sessionID, 3*time.Second)
	s.installDialogBridge(callCtx, sessionID)
}

func (s *Supervisor) admitDialog(kind, message, defaultPrompt, sessionID, frameID, bridgeRequestID string) {
	s.mu.Lock()
	s.dialogSeq++
	dialog := PendingDialog{ID: fmt.Sprintf("d-%d", s.dialogSeq), Type: kind, Message: redact.Force(message), DefaultPrompt: redact.Force(defaultPrompt), OpenedAt: float64(time.Now().UnixNano()) / 1e9, FrameID: frameID, sessionID: sessionID, bridgeRequestID: bridgeRequestID}
	auto := false
	archive := false
	switch s.policy {
	case DialogAutoAccept:
		auto, archive = true, true
		if kind == "prompt" {
			dialog.DefaultPrompt = defaultPrompt
		}
	case DialogAutoDismiss:
		archive = true
	}
	if archive {
		s.archiveLocked(dialog, "auto_policy")
	} else {
		s.pending[dialog.ID] = dialog
	}
	s.mu.Unlock()
	if auto {
		prompt := ""
		if kind == "prompt" {
			prompt = defaultPrompt
		}
		go func() { _ = s.respondDialog(context.Background(), dialog, true, prompt) }()
		return
	}
	if archive {
		go func() { _ = s.respondDialog(context.Background(), dialog, false, "") }()
		return
	}
	timer := time.AfterFunc(s.dialogTimeout, func() {
		s.mu.Lock()
		_, exists := s.pending[dialog.ID]
		if exists {
			delete(s.pending, dialog.ID)
			s.archiveLocked(dialog, "watchdog")
		}
		s.mu.Unlock()
		if exists {
			_ = s.respondDialog(context.Background(), dialog, false, "")
		}
	})
	s.mu.Lock()
	s.watchdogs[dialog.ID] = timer
	s.mu.Unlock()
}

func (s *Supervisor) archiveLocked(dialog PendingDialog, closedBy string) {
	s.recent = append(s.recent, DialogRecord{ID: dialog.ID, Type: dialog.Type, Message: dialog.Message, OpenedAt: dialog.OpenedAt, ClosedAt: float64(time.Now().UnixNano()) / 1e9, ClosedBy: closedBy, FrameID: dialog.FrameID})
	if len(s.recent) > RecentDialogsMax*2 {
		s.recent = s.recent[len(s.recent)-RecentDialogsMax:]
	}
}

func (s *Supervisor) retireDialog(id, closedBy string) {
	s.mu.Lock()
	dialog, ok := s.pending[id]
	if ok {
		delete(s.pending, id)
		s.archiveLocked(dialog, closedBy)
	}
	if timer := s.watchdogs[id]; timer != nil {
		timer.Stop()
		delete(s.watchdogs, id)
	}
	s.mu.Unlock()
	_ = ok
}

func (s *Supervisor) respondDialog(ctx context.Context, dialog PendingDialog, accept bool, prompt string) error {
	if dialog.bridgeRequestID != "" {
		body, _ := json.Marshal(map[string]any{"accept": accept, "dialog_id": dialog.ID, "prompt_text": prompt})
		_, _ = s.call(ctx, dialog.sessionID, "Fetch.fulfillRequest", map[string]any{"requestId": dialog.bridgeRequestID, "responseCode": 200,
			"responseHeaders": []any{map[string]any{"name": "Content-Type", "value": "application/json"}, map[string]any{"name": "Access-Control-Allow-Origin", "value": "*"}},
			"body":            base64.StdEncoding.EncodeToString(body)}, 5*time.Second)
		return nil
	}
	params := map[string]any{"accept": accept}
	if dialog.Type == "prompt" && prompt != "" {
		params["promptText"] = prompt
	}
	_, err := s.call(ctx, dialog.sessionID, "Page.handleJavaScriptDialog", params, 5*time.Second)
	return err
}

// RespondDialog answers one queued dialog. Multiple queued dialogs require an id.
func (s *Supervisor) RespondDialog(ctx context.Context, action, promptText, dialogID string) (PendingDialog, error) {
	if action != "accept" && action != "dismiss" {
		return PendingDialog{}, fmt.Errorf("action must be 'accept' or 'dismiss', got %q", action)
	}
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return PendingDialog{}, errors.New("supervisor is not active")
	}
	if len(s.pending) == 0 {
		s.mu.Unlock()
		return PendingDialog{}, errors.New("no dialog is currently open")
	}
	var dialog PendingDialog
	if dialogID != "" {
		var ok bool
		dialog, ok = s.pending[dialogID]
		if !ok {
			ids := make([]string, 0, len(s.pending))
			for id := range s.pending {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			s.mu.Unlock()
			return PendingDialog{}, fmt.Errorf("dialog_id %q not found (known: %v)", dialogID, ids)
		}
	} else {
		if len(s.pending) > 1 {
			ids := make([]string, 0, len(s.pending))
			for id := range s.pending {
				ids = append(ids, id)
			}
			sort.Strings(ids)
			s.mu.Unlock()
			return PendingDialog{}, fmt.Errorf("%d pending dialogs; specify dialog_id. Candidates: %v", len(ids), ids)
		}
		for _, pending := range s.pending {
			dialog = pending
			break
		}
	}
	delete(s.pending, dialog.ID)
	s.archiveLocked(dialog, "agent")
	if timer := s.watchdogs[dialog.ID]; timer != nil {
		timer.Stop()
		delete(s.watchdogs, dialog.ID)
	}
	s.mu.Unlock()
	_ = s.respondDialog(ctx, dialog, action == "accept", promptText)
	return dialog, nil
}

func (s *Supervisor) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{Pending: []PendingDialog{}, Recent: append([]DialogRecord(nil), s.recent...), Active: s.active, TaskID: s.taskID}
	for _, dialog := range s.pending {
		out.Pending = append(out.Pending, dialog)
	}
	sort.Slice(out.Pending, func(i, j int) bool { return out.Pending[i].ID < out.Pending[j].ID })
	if len(out.Recent) > RecentDialogsMax {
		out.Recent = out.Recent[len(out.Recent)-RecentDialogsMax:]
	}
	out.FrameTree = s.frameTreeLocked()
	return out
}

func (s *Supervisor) frameTreeLocked() map[string]any {
	var top *FrameInfo
	for _, frame := range s.frames {
		if frame.ParentFrameID == "" && (top == nil || top.OOPIF && !frame.OOPIF) {
			copy := frame
			top = &copy
		}
	}
	if top == nil {
		return map[string]any{"top": nil, "children": []any{}, "truncated": false}
	}
	children := []any{}
	queue := []struct {
		frame FrameInfo
		depth int
	}{}
	for _, frame := range s.frames {
		if frame.ParentFrameID == top.FrameID {
			queue = append(queue, struct {
				frame FrameInfo
				depth int
			}{frame, 1})
		}
	}
	visited := map[string]bool{top.FrameID: true}
	truncated := false
	for len(queue) > 0 && len(children) < frameTreeMaxEntries {
		item := queue[0]
		queue = queue[1:]
		if visited[item.frame.FrameID] {
			continue
		}
		visited[item.frame.FrameID] = true
		if item.frame.OOPIF && item.depth > frameTreeMaxOOPIFDepth {
			truncated = true
			continue
		}
		children = append(children, item.frame)
		for _, frame := range s.frames {
			if frame.ParentFrameID == item.frame.FrameID {
				queue = append(queue, struct {
					frame FrameInfo
					depth int
				}{frame, item.depth + 1})
			}
		}
	}
	return map[string]any{"top": *top, "children": children, "truncated": truncated || len(queue) > 0}
}

// Evaluate runs JavaScript in the current page or a validated child session.
func (s *Supervisor) Evaluate(ctx context.Context, expression, sessionID string, returnByValue, awaitPromise bool, timeout time.Duration) (map[string]any, error) {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return nil, errors.New("supervisor is not active")
	}
	current := s.pageSession
	document := s.documents[current]
	s.mu.Unlock()
	if current == "" {
		return nil, errors.New("supervisor has no attached page session")
	}
	if sessionID != "" && sessionID != current {
		return nil, ErrSessionChanged
	}
	params := map[string]any{"expression": expression, "returnByValue": returnByValue, "awaitPromise": awaitPromise, "userGesture": true}
	result, err := s.call(ctx, current, "Runtime.evaluate", params, timeout)
	if err != nil && returnByValue && strings.Contains(strings.ToLower(err.Error()), "reference chain is too long") {
		params["returnByValue"] = false
		result, err = s.call(ctx, current, "Runtime.evaluate", params, timeout)
		returnByValue = false
	}
	if err != nil {
		return nil, err
	}
	payload, _ := result["result"].(map[string]any)
	if exception, ok := payload["exceptionDetails"].(map[string]any); ok {
		text := strMap(exception["text"])
		if text == "" {
			text = "JavaScript exception"
		}
		if detail, ok := exception["exception"].(map[string]any); ok && strMap(detail["description"]) != "" {
			text += ": " + strMap(detail["description"])
		}
		return nil, errors.New(redact.Force(text))
	}
	remote, _ := payload["result"].(map[string]any)
	kind := strMap(remote["type"])
	value := remote["value"]
	if value == nil && kind == "undefined" {
		value = nil
	}
	if value == nil {
		value = remote["description"]
	}
	if value == nil {
		value = remote["unserializableValue"]
	}
	return map[string]any{"result": value, "result_type": kind, "document": document, "session_id": current}, nil
}

func (s *Supervisor) CurrentPageSession() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		return ""
	}
	return s.pageSession
}

// CurrentPageTarget returns the page target the supervisor currently drives.
func (s *Supervisor) CurrentPageTarget() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		return ""
	}
	return s.pageTarget
}

// Document returns the navigation generation for one attached page session.
func (s *Supervisor) Document(sessionID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.documents[sessionID]
}

// EvaluateOn sends a command through the current connection at a validated
// target session. Browser-level commands use an empty session id.
func (s *Supervisor) EvaluateOn(ctx context.Context, sessionID, method string, params any, timeout time.Duration) (map[string]any, error) {
	return s.call(ctx, sessionID, method, params, timeout)
}

// InsertText sends trusted browser input after the caller validated focus.
func (s *Supervisor) InsertText(ctx context.Context, text, sessionID string, document int, timeout time.Duration) error {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return errors.New("supervisor is not active")
	}
	if sessionID == "" || sessionID != s.pageSession {
		s.mu.Unlock()
		return ErrSessionChanged
	}
	if s.documents[sessionID] != document {
		s.mu.Unlock()
		return ErrDocumentChanged
	}
	s.mu.Unlock()
	_, err := s.call(ctx, sessionID, "Input.insertText", map[string]any{"text": text}, timeout)
	return err
}

func (s *Supervisor) SetDrivenTarget(targetID string) {
	s.mu.Lock()
	s.drivenTarget = targetID
	s.mu.Unlock()
}

func (s *Supervisor) FrameSession(frameID string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	frame, ok := s.frames[frameID]
	if !ok {
		return "", false
	}
	return frame.SessionID, frame.OOPIF && frame.SessionID != ""
}

// FocusPage attaches to a page on one of the exact saved origins.
func (s *Supervisor) FocusPage(ctx context.Context, origins []string, accept string, timeout time.Duration) (map[string]any, error) {
	conn := s.connection()
	if conn == nil {
		return nil, errors.New("supervisor is not connected")
	}
	rows, err := conn.Targets(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	driven := s.drivenTarget
	s.mu.Unlock()
	var candidates []map[string]any
	for _, row := range rows {
		rawURL := strMap(row["url"])
		if row["type"] != "page" || !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			continue
		}
		origin, err := Origin(rawURL)
		if err != nil {
			continue
		}
		for _, wanted := range origins {
			if wanted == "" || wanted == origin {
				candidates = append(candidates, row)
				break
			}
		}
	}
	probe := accept
	var own []map[string]any
	for _, row := range candidates {
		if strMap(row["targetId"]) == driven {
			own = append(own, row)
		}
	}
	if len(own) > 0 {
		candidates, probe = own, ""
	}
	for _, row := range candidates {
		sid, err := s.attachPage(ctx, strMap(row["targetId"]), timeout)
		if err != nil {
			continue
		}
		if probe != "" {
			result, err := s.call(ctx, sid, "Runtime.evaluate", map[string]any{"expression": probe, "returnByValue": true}, timeout)
			if err != nil || !truthy(result["result"]) {
				_, _ = s.call(ctx, "", "Target.detachFromTarget", map[string]any{"sessionId": sid}, time.Second)
				continue
			}
		}
		s.mu.Lock()
		s.pageSession, s.pageTarget = sid, strMap(row["targetId"])
		s.mu.Unlock()
		return map[string]any{"url": row["url"], "session_id": sid}, nil
	}
	return nil, fmt.Errorf("no open page on %s", strings.Join(origins, ", "))
}

func Origin(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return "", errors.New("invalid origin")
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" && !(scheme == "https" && port == "443" || scheme == "http" && port == "80") {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

func truthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return v != "" && v != "false"
	case float64:
		return v != 0
	case int:
		return v != 0
	case map[string]any:
		result, _ := v["result"].(map[string]any)
		return truthy(result["value"])
	}
	return false
}

func (s *Supervisor) connection() *Conn {
	s.connMu.RLock()
	defer s.connMu.RUnlock()
	return s.conn
}

func (s *Supervisor) setConnection(conn *Conn) {
	s.connMu.Lock()
	s.conn = conn
	s.connMu.Unlock()
}

func strMap(value any) string {
	text, _ := value.(string)
	return text
}

const dialogBridgeScript = `(() => {
  if (window.__hermesDialogBridgeInstalled) return;
  window.__hermesDialogBridgeInstalled = true;
  const ENDPOINT = "http://hermes-dialog-bridge.invalid/";
  function ask(kind, message, defaultPrompt) {
    try {
      const xhr = new XMLHttpRequest();
      const params = new URLSearchParams({kind: String(kind || ""), message: String(message == null ? "" : message), default_prompt: String(defaultPrompt == null ? "" : defaultPrompt)});
      xhr.open("GET", ENDPOINT + "?" + params.toString(), false);
      xhr.send(null);
      if (xhr.status !== 200) return null;
      let parsed;
      try { parsed = JSON.parse(xhr.responseText || ""); } catch (e) { return null; }
      if (kind === "alert") return undefined;
      if (kind === "confirm") return Boolean(parsed && parsed.accept);
      if (kind === "prompt") { if (!parsed || !parsed.accept) return null; return parsed.prompt_text == null ? "" : String(parsed.prompt_text); }
      return null;
    } catch (e) { return null; }
  }
  window.alert = function(message) { ask("alert", message, ""); };
  window.confirm = function(message) { const r = ask("confirm", message, ""); return r === null ? false : Boolean(r); };
  window.prompt = function(message, def) { const r = ask("prompt", message, def == null ? "" : def); return r === null ? null : String(r); };
})();`
