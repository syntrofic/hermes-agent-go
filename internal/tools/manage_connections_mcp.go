package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/connectors"
	"github.com/syntrofic/hermes-agent-go/internal/dotenv"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"github.com/syntrofic/hermes-agent-go/internal/mcp"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

type mcpWork struct {
	done  chan struct{}
	tools []string
	err   error
	oauth string
}

type mcpRunner struct {
	action   string
	env      Env
	backend  MCPBackend
	op       *connectors.Operation
	work     map[string]*mcpWork
	approved map[string]map[string]string
	byName   map[string]*connectors.Target
}

func newMCPRunner(action string, env Env) *mcpRunner {
	return &mcpRunner{
		action: action, env: env, work: map[string]*mcpWork{}, approved: map[string]map[string]string{},
		byName: map[string]*connectors.Target{},
	}
}

func runMCPConnectionAction(action string, names []string, env Env) string {
	backend := env.MCPBackend
	if backend == nil {
		backend = defaultMCPBackend()
	}
	if message := validateMCPConnectionNames(backend, env, action, names); message != "" {
		return officialJSON(map[string]any{"error": message})
	}
	runner := newMCPRunner(action, env)
	runner.backend = backend
	targets := make([]*connectors.Target, 0, len(names))
	for _, name := range names {
		targets = append(targets, &connectors.Target{Name: name, Kind: "mcp", Action: action, State: "pending"})
	}
	now := time.Now()
	op := connectors.NewOperation(connectionProfileHome(env), connectionSessionKey(env), connectionOwner(env), targets, now)
	runner.op = op
	for _, target := range targets {
		runner.byName[target.Name] = target
	}
	if env.ConnectionCallback == nil || !env.CardSurface {
		for _, name := range names {
			runner.noCard(name)
		}
		for _, name := range names {
			runner.waitNoCardWork(name)
		}
		payload := connectionOperationResult(op, true)
		status := "settled"
		for _, target := range op.Targets {
			if target.State == "initiated" {
				status = "initiated"
			}
		}
		payload["status"], payload["note"] = status, mcpNoCardNote
		return officialJSON(payload)
	}
	opened, err := connectors.Open(op)
	if err != nil {
		return officialJSON(map[string]any{"error": "a connection operation is already open in this session; it settles when the user finishes with the card, on Continue, or at its deadline. Do not start another."})
	}
	defer connectors.Close(opened)
	defer unregisterConnectionRunner(opened.ID)
	runner.op = opened
	registerConnectionRunner(opened, runner)
	for _, target := range targets {
		runner.byName[target.Name] = target
	}
	runner.prepare()
	opened.SettleIfResolved(now)
	if !opened.Settled() {
		if answer := env.ConnectionCallback(opened.RequestPayload()); answer != nil {
			runner.applyAnswer(answer)
		}
		watchMCPOperation(env, opened, runner)
	}
	payload := connectionOperationResult(opened, false)
	payload["status"], payload["note"] = "settled", mcpConnectionNote
	return officialJSON(payload)
}

func validateMCPConnectionNames(backend MCPBackend, env Env, action string, names []string) string {
	catalog, err := backend.Catalog()
	if err != nil {
		return "could not read the MCP catalog: " + redact.Force(err.Error())
	}
	configured, err := backend.Configured(env)
	if err != nil {
		return "could not read configured MCP servers: " + redact.Force(err.Error())
	}
	catalogSet, configuredSet := map[string]bool{}, map[string]bool{}
	catalogNames := make([]string, 0, len(catalog))
	for _, entry := range catalog {
		catalogSet[entry.Name] = true
		catalogNames = append(catalogNames, entry.Name)
	}
	for _, name := range configured {
		configuredSet[name] = true
	}
	sort.Strings(catalogNames)
	sort.Strings(configured)
	allowed := catalogSet
	if action != "install" {
		allowed = configuredSet
	}
	unknown := []string{}
	for _, name := range names {
		if !allowed[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return ""
	}
	if action == "install" {
		message := fmt.Sprintf("unknown MCP server(s) for install: %s. Install works for catalog entries only: %s.", strings.Join(unknown, ", "), strings.Join(catalogNames, ", "))
		if len(configured) > 0 {
			message += fmt.Sprintf(" Already configured (use enable/authorize): %s.", strings.Join(configured, ", "))
		}
		return message
	}
	message := fmt.Sprintf("unknown MCP server(s) for %s: %s. %s works for servers already in mcp_servers: %s.", action, strings.Join(unknown, ", "), action, strings.Join(configured, ", "))
	if len(catalogNames) > 0 {
		message += fmt.Sprintf(" Catalog entries you can install: %s.", strings.Join(catalogNames, ", "))
	}
	return message
}

func (r *mcpRunner) backendFor() MCPBackend {
	if r.backend != nil {
		return r.backend
	}
	if r.env.MCPBackend != nil {
		return r.env.MCPBackend
	}
	return defaultMCPBackend()
}

func (r *mcpRunner) prepare() {
	for _, target := range r.op.Targets {
		switch r.action {
		case "authorize":
			r.startOAuth(target, "backend_watcher")
		case "install":
			specs, err := r.backendFor().RequiredEnv(target.Name)
			if err != nil {
				r.fail(target, mcpErrorDetail(err, r.approved[target.Name]))
				continue
			}
			fields := []any{}
			missing := []string{}
			for _, spec := range specs {
				if envValueForProfile(r.env, spec.Name) != "" {
					continue
				}
				fields = append(fields, map[string]any{
					"name": spec.Name, "prompt": spec.Prompt, "required": spec.Required,
					"secret": spec.Secret, "default": nonSecretDefault(spec),
				})
				if spec.Required {
					missing = append(missing, spec.Name)
				}
			}
			if target.Extra == nil {
				target.Extra = map[string]any{}
			}
			target.Extra["required_env"] = fields
			detail := ""
			if len(missing) > 0 {
				detail = "waiting for " + strings.Join(missing, ", ")
			}
			_ = r.op.Refresh(target.Name, detail, "", "backend_watcher")
		case "enable":
			// The approval itself authorizes the configuration change.
		}
	}
}

func nonSecretDefault(spec mcp.EnvVarSpec) string {
	if spec.Secret {
		return ""
	}
	return spec.Default
}

func envValueForProfile(env Env, key string) string {
	if key == "HERMES_SAFE_MODE" || key == "HERMES_IGNORE_USER_CONFIG" {
		return strings.TrimSpace(os.Getenv(key))
	}
	if values := dotenv.ParseFile(filepath.Join(connectionProfileHome(env), ".env")); values != nil {
		if value := strings.TrimSpace(values[key]); value != "" {
			return value
		}
	}
	if strings.TrimSpace(env.HermesHome) == "" || samePath(connectionProfileHome(env), home.Dir()) {
		return os.Getenv(key)
	}
	return ""
}

func samePath(a, b string) bool {
	if resolved, err := filepath.EvalSymlinks(a); err == nil {
		a = resolved
	}
	if resolved, err := filepath.EvalSymlinks(b); err == nil {
		b = resolved
	}
	left, errA := filepath.Abs(a)
	right, errB := filepath.Abs(b)
	return errA == nil && errB == nil && left == right
}

func (r *mcpRunner) noCard(name string) {
	target := r.byName[name]
	if target == nil {
		return
	}
	switch r.action {
	case "authorize":
		r.startOAuth(target, "backend_watcher")
	case "enable":
		r.spawn(target, func() ([]string, error) { return r.backendFor().Enable(r.env, name) })
	case "install":
		specs, err := r.backendFor().RequiredEnv(name)
		if err != nil {
			r.fail(target, mcpErrorDetail(err, nil))
			return
		}
		missing := []string{}
		for _, spec := range specs {
			if spec.Required && envValueForProfile(r.env, spec.Name) == "" {
				missing = append(missing, spec.Name)
			}
		}
		if len(missing) > 0 {
			r.fail(target, fmt.Sprintf("set %s in the environment or %s/.env, then install again", strings.Join(missing, ", "), connectionProfileHome(r.env)))
			return
		}
		r.spawn(target, func() ([]string, error) { return r.backendFor().Install(r.env, name, map[string]string{}, true) })
	}
}

func (r *mcpRunner) startOAuth(target *connectors.Target, actor string) {
	id, link, err := r.backendFor().StartOAuth(r.env, target.Name, "")
	if err != nil {
		r.fail(target, mcpErrorDetail(err, r.approved[target.Name]))
		return
	}
	r.work[target.Name] = &mcpWork{oauth: id}
	_ = r.op.Transition(target.Name, "initiated", actor, map[string]any{"connect_url": link, "detail": ""})
}

func (r *mcpRunner) spawn(target *connectors.Target, call func() ([]string, error)) {
	work := &mcpWork{done: make(chan struct{})}
	r.work[target.Name] = work
	go func() {
		tools, err := call()
		work.tools, work.err = tools, err
		close(work.done)
		r.op.Wake()
	}()
}

func (r *mcpRunner) waitNoCardWork(name string) {
	work := r.work[name]
	if work == nil || work.done == nil {
		return
	}
	select {
	case <-work.done:
		if work.err == nil {
			r.connected(r.byName[name], work.tools, "")
		}
	case <-connectionContext(r.env).Done():
	}
}

func (r *mcpRunner) approve(target *connectors.Target, env map[string]string) {
	approved := map[string]string{}
	for key, value := range r.approved[target.Name] {
		approved[key] = value
	}
	for key, value := range env {
		approved[key] = value
	}
	if r.action == "install" {
		specs, err := r.backendFor().RequiredEnv(target.Name)
		if err != nil {
			r.fail(target, mcpErrorDetail(err, approved))
			return
		}
		declared := map[string]mcp.EnvVarSpec{}
		for _, spec := range specs {
			declared[spec.Name] = spec
		}
		for key := range approved {
			if _, ok := declared[key]; !ok {
				r.fail(target, fmt.Sprintf("'%s' does not declare the environment variable %s", target.Name, key))
				return
			}
		}
		missing := []string{}
		for _, spec := range specs {
			if spec.Required && approved[spec.Name] == "" && envValueForProfile(r.env, spec.Name) == "" {
				missing = append(missing, spec.Name)
			}
		}
		if len(missing) > 0 {
			_ = r.op.Refresh(target.Name, "waiting for "+strings.Join(missing, ", "), "", "backend_watcher")
			return
		}
	}
	r.approved[target.Name] = approved
	actor := "backend_watcher"
	if target.State == "failed" || target.State == "expired" {
		actor = "user"
	}
	if err := r.op.Transition(target.Name, "initiated", actor, map[string]any{"detail": "", "required_env": []any{}}); err != nil {
		return
	}
	switch r.action {
	case "authorize":
		r.startOAuth(target, actor)
	case "enable":
		r.spawn(target, func() ([]string, error) { return r.backendFor().Enable(r.env, target.Name) })
	case "install":
		r.spawn(target, func() ([]string, error) { return r.backendFor().Install(r.env, target.Name, approved, true) })
	}
}

func (r *mcpRunner) applyAnswer(answer map[string]any) {
	rawTargets, _ := answer["targets"].([]any)
	for _, raw := range rawTargets {
		row, _ := raw.(map[string]any)
		if row == nil {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(argString(row, "name", "")))
		target := r.byName[name]
		if target == nil {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(argString(row, "status", ""))) {
		case "skipped":
			if work := r.work[name]; work != nil && work.oauth != "" {
				_ = r.backendFor().CancelOAuth(r.env, name, work.oauth)
				delete(r.work, name)
			}
			_ = r.op.Transition(name, "skipped", "user", nil)
		case "approved":
			if target.State == "pending" || target.State == "failed" || target.State == "expired" || target.State == "initiated" && r.work[name] == nil {
				r.approve(target, answerStringMap(row["env"]))
			}
		}
	}
}

func answerStringMap(raw any) map[string]string {
	values, _ := raw.(map[string]any)
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		if text, ok := value.(string); ok {
			out[key] = text
		}
	}
	return out
}

func watchMCPOperation(env Env, op *connectors.Operation, runner *mcpRunner) {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if op.Settled() {
			return
		}
		now := time.Now()
		if !now.Before(op.DeadlineAt) {
			op.Settle("deadline", now)
			return
		}
		runner.observe()
		if op.SettleIfResolved(now) || op.Settled() {
			return
		}
		select {
		case <-ticker.C:
		case <-connectionContext(env).Done():
			op.Settle("interrupt", time.Now())
			return
		}
	}
}

func (r *mcpRunner) observe() {
	for _, target := range r.op.Targets {
		if target.State != "pending" && target.State != "initiated" {
			continue
		}
		work := r.work[target.Name]
		if work == nil {
			continue
		}
		if work.oauth != "" {
			status, detail, tools, err := r.backendFor().PollOAuth(r.env, target.Name, work.oauth)
			if err != nil {
				r.fail(target, mcpErrorDetail(err, r.approved[target.Name]))
				delete(r.work, target.Name)
				continue
			}
			switch status {
			case "approved":
				delete(r.work, target.Name)
				r.connected(target, tools, "")
			case "error", "expired":
				delete(r.work, target.Name)
				r.fail(target, firstNonEmpty(detail, "the authorization flow failed"))
			}
			continue
		}
		select {
		case <-work.done:
			delete(r.work, target.Name)
			var started *mcpInstallStarted
			if errors.As(work.err, &started) {
				r.connected(target, nil, "")
				continue
			}
			if work.err != nil {
				r.fail(target, mcpErrorDetail(work.err, r.approved[target.Name]))
				continue
			}
			r.connected(target, work.tools, "")
		default:
		}
	}
}

func (r *mcpRunner) connected(target *connectors.Target, tools []string, discoveryError string) {
	tools = sortedConnectionNames(tools)
	fields := map[string]any{"tools": tools}
	if discoveryError != "" {
		fields["discovery_error"] = discoveryError
	}
	_ = r.op.Transition(target.Name, "connected", "backend_watcher", fields)
}

func (r *mcpRunner) fail(target *connectors.Target, detail string) {
	detail = firstNonEmpty(detail, "MCP operation failed")
	if target.State == "failed" {
		_ = r.op.Refresh(target.Name, detail, "", "backend_watcher")
		return
	}
	_ = r.op.Transition(target.Name, "failed", "backend_watcher", map[string]any{"detail": detail})
}

func mcpErrorDetail(err error, approved map[string]string) string {
	var discovery *mcpDiscoveryError
	if errors.As(err, &discovery) {
		return discovery.Detail
	}
	var started *mcpInstallStarted
	if errors.As(err, &started) {
		return started.Error()
	}
	text := err.Error()
	for _, value := range approved {
		if len(value) > 0 {
			text = strings.ReplaceAll(text, value, "[REDACTED]")
		}
	}
	return redact.Force(text)
}

// applyConnectionOperationAnswer is called by the gateway before the generic
// user-safe responder. It keeps the backend registry synchronized with RPC
// answers without widening the model-facing operation result.
func applyConnectionOperationAnswer(op *connectors.Operation, answer map[string]any) {
	if runner := lookupConnectionRunner(op.ID); runner != nil {
		runner.applyAnswer(answer)
	}
}

var connectionAnswerRunners = struct {
	sync.RWMutex
	rows map[string]*mcpRunner
}{rows: map[string]*mcpRunner{}}

func registerConnectionRunner(op *connectors.Operation, runner *mcpRunner) {
	connectionAnswerRunners.Lock()
	defer connectionAnswerRunners.Unlock()
	connectionAnswerRunners.rows[op.ID] = runner
}

func lookupConnectionRunner(id string) *mcpRunner {
	connectionAnswerRunners.RLock()
	defer connectionAnswerRunners.RUnlock()
	return connectionAnswerRunners.rows[id]
}

func unregisterConnectionRunner(id string) {
	connectionAnswerRunners.Lock()
	defer connectionAnswerRunners.Unlock()
	delete(connectionAnswerRunners.rows, id)
}

func respondToConnectionCard(op *connectors.Operation, answer map[string]any) {
	applyConnectionOperationAnswer(op, answer)
	targets := []map[string]any{}
	if rows, ok := answer["targets"].([]any); ok {
		for _, raw := range rows {
			if row, ok := raw.(map[string]any); ok {
				targets = append(targets, row)
			}
		}
	}
	settledBy, _ := answer["settled_by"].(string)
	said, _ := answer["said"].(string)
	_, _ = connectors.Respond(op, targets, settledBy, said, time.Now())
}
