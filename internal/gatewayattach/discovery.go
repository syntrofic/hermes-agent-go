package gatewayattach

import (
	"encoding/json"
	"errors"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DiscoverEndpoint is official discover_gateway_endpoint.
func DiscoverEndpoint(profileHome string, timeout time.Duration) (Discovery, error) {
	if timeout <= 0 || math.IsInf(float64(timeout), 0) || math.IsNaN(float64(timeout)) {
		return Discovery{}, errors.New("timeout must be finite and positive")
	}
	canon, err := canonicalHome(profileHome)
	if err != nil {
		return Discovery{}, err
	}
	home, err := overlayOwnerHome(canon)
	if err != nil {
		home = canon
	}
	payload, err := queryIdentify(home, timeout)
	if err != nil {
		return mapDiscoverErr(home, err), nil
	}
	return endpointFromIdentify(payload, home, ""), nil
}

func mapDiscoverErr(home string, err error) Discovery {
	if errors.Is(err, os.ErrNotExist) || isConnRefused(err) {
		return missingOwnerVerdict(home)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || isTimeout(err) {
		return Discovery{State: StateInaccessible, ReasonCode: "control_timeout"}
	}
	var de *DiscoveryError
	if errors.As(err, &de) {
		detail := de.BoundedDetail(500)
		return Discovery{State: StateInaccessible, ReasonCode: de.Reason, Detail: detail}
	}
	if errors.Is(err, os.ErrPermission) {
		return Discovery{State: StateInaccessible, ReasonCode: "authorization"}
	}
	var pe *os.PathError
	if errors.As(err, &pe) && errors.Is(pe.Err, syscall.EACCES) {
		return Discovery{State: StateInaccessible, ReasonCode: "authorization"}
	}
	return Discovery{State: StateInaccessible, ReasonCode: "invalid_control_peer"}
}

func isConnRefused(err error) bool {
	if errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var ne *net.OpError
	return errors.As(err, &ne) && errors.Is(ne.Err, syscall.ECONNREFUSED)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func missingOwnerVerdict(home string) Discovery {
	state := missingOwnerState(home)
	return Discovery{State: State(state)}
}

func missingOwnerState(home string) string {
	lock := filepath.Join(home, "gateway.lock")
	if _, err := os.Lstat(lock); errors.Is(err, os.ErrNotExist) {
		return "absent"
	}
	if err := privateLock(lock); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "absent"
		}
		return "inaccessible"
	}
	active, err := lockActiveStrict(lock)
	if err != nil {
		return "inaccessible"
	}
	if active {
		return "starting"
	}
	return "absent"
}

func lockActiveStrict(lockPath string) (bool, error) {
	f, err := os.OpenFile(lockPath, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	// Try non-blocking exclusive flock; if we get it, lock is free (absent).
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		return false, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return true, nil
	}
	return false, err
}

func endpointFromIdentify(payload map[string]any, home, controlHome string) Discovery {
	prot, ok := asInt(payload["runtime_protocol"])
	if !ok || prot != 1 {
		return Discovery{State: StateIncompatible, ReasonCode: "runtime_protocol"}
	}
	profiles, ok := payload["served_profiles"].([]any)
	if !ok {
		return Discovery{State: StateInaccessible, ReasonCode: "profile_mismatch"}
	}
	wanted, _ := canonicalHome(home)
	var matches []map[string]any
	for _, p := range profiles {
		m, ok := p.(map[string]any)
		if !ok {
			continue
		}
		h, _ := m["home"].(string)
		if h == "" {
			continue
		}
		ch, err := canonicalHome(h)
		if err != nil {
			continue
		}
		if ch == wanted {
			matches = append(matches, m)
		}
	}
	if len(matches) != 1 {
		return Discovery{State: StateInaccessible, ReasonCode: "profile_mismatch"}
	}
	pid, _ := matches[0]["profile_id"].(string)
	if pid == "" {
		return Discovery{State: StateInaccessible, ReasonCode: "profile_mismatch"}
	}
	state, _ := payload["state"].(string)
	drainReason, _ := payload["drain_reason"].(string)
	restartWait := state == "draining" && drainReason == RestartWaitReason
	if (state == "starting" || state == "draining" || state == "conflict") && !restartWait {
		rc := ""
		if state == "draining" && drainReason == "idle_exit" {
			rc = "idle_exit"
		}
		return Discovery{State: State(state), ReasonCode: rc}
	}
	if state != "ready" && !restartWait {
		return Discovery{State: StateInaccessible, ReasonCode: "invalid_runtime_state"}
	}
	capsRaw, ok := payload["capabilities"].([]any)
	if !ok {
		return Discovery{State: StateIncompatible, ReasonCode: "session_authority_unavailable"}
	}
	caps := make([]string, 0, len(capsRaw))
	hasAuth := false
	for _, c := range capsRaw {
		s, ok := c.(string)
		if !ok {
			return Discovery{State: StateIncompatible, ReasonCode: "session_authority_unavailable"}
		}
		if s == "session-authority-v1" {
			hasAuth = true
		}
		caps = append(caps, s)
	}
	if !hasAuth {
		return Discovery{State: StateIncompatible, ReasonCode: "session_authority_unavailable"}
	}
	epoch, ok := asInt(payload["authority_epoch"])
	if !ok || epoch <= 0 {
		return Discovery{State: StateInaccessible, ReasonCode: "invalid_runtime_identity"}
	}
	instance, _ := payload["instance_id"].(string)
	if instance == "" {
		return Discovery{State: StateInaccessible, ReasonCode: "invalid_runtime_identity"}
	}
	origin, _ := payload["api_origin"].(string)
	if !validAPIOrigin(origin) {
		return Discovery{State: StateInaccessible, ReasonCode: "invalid_api_origin"}
	}
	supervisor, _ := payload["supervisor"].(string)
	switch supervisor {
	case "none", "systemd", "launchd", "windows", "external":
	default:
		return Discovery{State: StateInaccessible, ReasonCode: "invalid_supervisor"}
	}
	codeSHA, _ := payload["code_sha"].(string)
	st := StateReady
	rc := ""
	if restartWait {
		st = StateDraining
		rc = RestartWaitReason
	}
	return Discovery{
		State:      st,
		ReasonCode: rc,
		Endpoint: &Endpoint{
			ProfileID:       pid,
			InstanceID:      instance,
			AuthorityEpoch:  epoch,
			RuntimeProtocol: 1,
			APIOrigin:       origin,
			Supervisor:      supervisor,
			Capabilities:    caps,
			ControlHome:     controlHome,
			CodeSHA:         codeSHA,
		},
	}
}

func validAPIOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := u.Hostname()
	if host == "" || u.Port() == "" {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// RunElsewhereVerdict is official run_elsewhere_verdict (marker under profiles_run_elsewhere).
func RunElsewhereVerdict(home string) *Discovery {
	entry := runElsewhereForHome(home)
	if entry == "" {
		return nil
	}
	d := Discovery{State: StateInaccessible, ReasonCode: "profile_runs_elsewhere", Detail: truncate(entry, 500)}
	return &d
}

func runElsewhereForHome(home string) string {
	// Minimal port: look for <root>/profiles_run_elsewhere/<profile>.json when home is a profile dir.
	abs, err := filepath.Abs(expandHomePath(home))
	if err != nil {
		return ""
	}
	// default root: parent of profiles/ or hermes root
	var root, profile string
	if filepath.Base(filepath.Dir(abs)) == "profiles" {
		root = filepath.Dir(filepath.Dir(abs))
		profile = filepath.Base(abs)
	} else {
		return ""
	}
	path := filepath.Join(root, "profiles_run_elsewhere", profile+".json")
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(b, &obj) != nil {
		return ""
	}
	if msg, ok := obj["message"].(string); ok && msg != "" {
		return msg
	}
	plugin, _ := obj["plugin"].(string)
	if plugin == "" {
		plugin = "plugin"
	}
	return "profile " + profile + " runs elsewhere via " + plugin
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// ParseTimeoutSeconds parses CLI timeout string like official float(args.timeout).
func ParseTimeoutSeconds(s string) (time.Duration, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || !isFinitePos(f) {
		return 0, false
	}
	return time.Duration(f * float64(time.Second)), true
}

func isFinitePos(f float64) bool {
	return f > 0 && !math.IsInf(f, 0) && !math.IsNaN(f)
}
