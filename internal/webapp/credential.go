package webapp

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

const tokenFile = "session-token"

var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// Keep the directory descriptor pinned throughout creation and replacement.
// The lock also serializes an offline sign-out with gateway initialization.
func privateDirectory(home string) (*os.File, error) {
	if err := os.MkdirAll(home, 0700); err != nil {
		return nil, err
	}
	dir := filepath.Join(home, "webapp")
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	fd, err := unix.Open(dir, unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), dir)
	var st unix.Stat_t
	if err = unix.Fstat(fd, &st); err == nil && int(st.Uid) != os.Geteuid() {
		err = os.ErrPermission
	}
	if err == nil {
		err = f.Chmod(0700)
	}
	if err == nil {
		err = unix.Flock(fd, unix.LOCK_EX)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readCredential(dir int) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstatat(dir, tokenFile, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return "", nil
		}
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return "", os.ErrPermission
	}
	fd, err := unix.Openat(dir, tokenFile, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", nil
	}
	f := os.NewFile(uintptr(fd), tokenFile)
	defer f.Close()
	if err := unix.Fstat(fd, &st); err != nil {
		return "", err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return "", os.ErrPermission
	}
	if st.Mode&0077 != 0 || int(st.Uid) != os.Geteuid() || st.Size > 512 {
		return "", nil
	}
	b, err := io.ReadAll(io.LimitReader(f, 513))
	v := strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff"))
	if err != nil || len(b) > 512 || !tokenShape.MatchString(v) {
		return "", nil
	}
	return v, nil
}

func createPrivate(dir int, name, body string) error {
	fd, err := unix.Openat(dir, name, unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), name)
	if _, err = f.WriteString(body); err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = unix.Unlinkat(dir, name, 0)
	}
	return err
}

func credential(home string, rotate bool) (token string, err error) {
	defer func() {
		if err != nil {
			err = fmt.Errorf("could not store the Webapp's browser credential in %s (%w)", filepath.Join(home, "webapp", tokenFile), err)
		}
	}()
	d, err := privateDirectory(home)
	if err != nil {
		return "", err
	}
	defer d.Close()
	dir := int(d.Fd())
	token, err = readCredential(dir)
	if err != nil || (!rotate && token != "") {
		return token, err
	}
	token = secret()
	tmp := ".tmp-" + secret()
	if err = createPrivate(dir, tmp, token+"\n"); err != nil {
		return "", err
	}
	if err = unix.Renameat(dir, tmp, dir, tokenFile); err != nil {
		_ = unix.Unlinkat(dir, tmp, 0)
		return "", err
	}
	return token, nil
}

// RotateOffline requires the caller to first confirm that no gateway owns
// this profile. A live gateway also has browser sockets and grants to revoke.
func RotateOffline(home string) error { _, err := credential(home, true); return err }

// LaunchPage keeps the private URL out of browser launcher argv and process
// listings. The browser should receive the local file: URL only.
func LaunchPage(home, link string) (string, error) {
	d, err := privateDirectory(home)
	if err != nil {
		return "", err
	}
	defer d.Close()
	dir := int(d.Fd())
	names, err := d.Readdirnames(-1)
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if strings.HasPrefix(name, "launch-") && strings.HasSuffix(name, ".html") {
			if err := unix.Unlinkat(dir, name, 0); err != nil && !errors.Is(err, unix.ENOENT) {
				return "", err
			}
		}
	}
	name := "launch-" + secret() + ".html"
	target := html.EscapeString(link)
	page := `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><meta http-equiv="Content-Security-Policy" content="default-src 'none'"><meta http-equiv="refresh" content="0;url=` + target + `"><title>Opening Hermes</title><p><a href="` + target + `">Open Hermes Webapp</a></p>` + "\n"
	if err := createPrivate(dir, name, page); err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(d.Name(), name))
}
