// Package botdesktop manages per-profile, private virtual Linux displays.
// It never uses the operator's personal DISPLAY, home session or VNC port.
package botdesktop

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	Agent = "agent"
	Human = "human"
)

type Lease struct {
	Holder string  `json:"holder"`
	Viewer string  `json:"viewer_id,omitempty"`
	Since  float64 `json:"since"`
	Reason string  `json:"reason"`
	Epoch  uint64  `json:"epoch"`
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func digest(value string) string { b := sha256.Sum256([]byte(value)); return hex.EncodeToString(b[:]) }

func (l Lease) Public() map[string]any {
	var hash any
	if l.Viewer != "" {
		hash = digest(l.Viewer)[:12]
	}
	return map[string]any{"holder": l.Holder, "viewer_id": nil, "viewer_hash": hash, "since": l.Since, "reason": l.Reason, "epoch": l.Epoch}
}

type Desktop struct{ Home string }

func New(home string) Desktop {
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	if target, err := filepath.EvalSymlinks(home); err == nil {
		home = target
	}
	return Desktop{Home: home}
}
func (d Desktop) dir() string             { return filepath.Join(d.Home, "bot-desktop") }
func (d Desktop) file(name string) string { return filepath.Join(d.dir(), name) }

func private(info os.FileInfo, kind os.FileMode) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Type() == kind && info.Mode().Perm()&0077 == 0 && (kind != 0 || stat.Nlink == 1)
}

func (d Desktop) ensure() error {
	if err := os.Mkdir(d.dir(), 0700); err != nil && !os.IsExist(err) {
		return err
	}
	f, err := os.OpenFile(d.dir(), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_DIRECTORY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !private(info, os.ModeDir) {
		return os.ErrPermission
	}
	return nil
}

func lockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && !private(info, 0) {
		err = os.ErrPermission
	}
	if err == nil {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (d Desktop) write(name string, data []byte) error {
	tmp, err := os.CreateTemp(d.dir(), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), d.file(name))
}

func (d Desktop) read(name string) (string, error) {
	st, err := os.Lstat(d.dir())
	if err != nil {
		return "", err
	}
	if !private(st, os.ModeDir) {
		return "", os.ErrPermission
	}
	f, err := os.OpenFile(d.file(name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !private(info, 0) || info.Size() > 128<<10 {
		return "", os.ErrPermission
	}
	b, err := io.ReadAll(io.LimitReader(f, 128<<10))
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")), err
}

func (d Desktop) Lease() Lease {
	raw, err := d.read("lease.json")
	if os.IsNotExist(err) {
		return Lease{Holder: Agent, Since: now()}
	}
	if err != nil {
		return Lease{Holder: Human, Viewer: "unreadable-lease", Since: now(), Reason: "lease file unreadable"}
	}
	l := Lease{Since: now()}
	if json.Unmarshal([]byte(raw), &l) != nil || l.Holder != Agent && l.Holder != Human {
		return Lease{Holder: Human, Viewer: "unreadable-lease", Since: now(), Reason: "lease file corrupt"}
	}
	return l
}

// HumanHasControl is the browser/input refusal. Force is only valid for an
// explicit desktop stop and is never a way around this fence.
var HumanHasControl = errors.New("A human has taken over this desktop (they may be entering a credential). Screen actions and captures are refused until they hand control back. Tell the user what you need in your reply.")

// AssertAgentMayAct returns the current lease after refusing human control.
func (d Desktop) AssertAgentMayAct() (Lease, error) {
	lease := d.Lease()
	if lease.Holder == Human {
		return lease, HumanHasControl
	}
	return lease, nil
}

// SharesBrowser reports whether a local browser shares this profile's
// human-visible desktop. A human lease still fences after the screen stops.
func (d Desktop) SharesBrowser() bool {
	return d.PublishedDisplay() != "" || d.Lease().Holder == Human
}

// Transition validates ownership and writes the replacement under the same
// private lock. A stale viewer can never evict a newer holder on disconnect.
func (d Desktop) Transition(viewer, reason string, take, force bool) (Lease, bool, error) {
	if take && viewer == "" {
		return Lease{}, false, errors.New("viewer_id required")
	}
	if err := d.ensure(); err != nil {
		return Lease{}, false, err
	}
	var lock *os.File
	var err error
	for i := 0; i < 100; i++ {
		lock, err = lockFile(d.file("lease.lock"))
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		return Lease{}, false, err
	}
	defer lock.Close()
	l := d.Lease()
	if take {
		if l.Holder == Human && l.Viewer == viewer {
			return l, false, nil
		}
		l.Holder, l.Viewer, l.Reason = Human, viewer, reason
	} else {
		if l.Holder == Agent || viewer == "" && !force || viewer != "" && viewer != l.Viewer {
			return l, false, nil
		}
		l.Holder, l.Viewer, l.Reason = Agent, "", ""
	}
	l.Since = now()
	l.Epoch++
	raw, err := json.Marshal(l)
	if err == nil {
		err = d.write("lease.json", raw)
	}
	if err != nil {
		return Lease{}, false, err
	}
	_ = d.Touch()
	return l, true, nil
}
func (d Desktop) Touch() error { return d.write("activity", nil) }
