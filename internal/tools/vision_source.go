package tools

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/home"
	"golang.org/x/sys/unix"
)

const visionIngestLimit = 50 << 20
const visionHostLimit = 250 << 20

func visionLocalPath(raw string, env Env) (string, string) {
	file := raw
	if strings.HasPrefix(strings.ToLower(raw), "file://") {
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Host != "" && u.Host != "localhost" {
			return "", visionUnsupportedScheme
		}
		file = u.Path
	}
	if isNTNamespacePath(file) {
		return "", ntNamespaceError(file, "Read")
	}
	candidate := expandPath(file, env.Cwd, env.Home)
	profile := env.HermesHome
	if profile == "" {
		profile = home.Dir()
	}
	backend := strings.ToLower(strings.TrimSpace(os.Getenv("TERMINAL_ENV")))
	if backend == "" {
		if cfg, err := config.LoadUser(filepath.Join(profile, "config.yaml")); err == nil && cfg != nil {
			raw, _ := config.GetNested(cfg, []string{"terminal", "backend"})
			backend, _ = raw.(string)
		}
	}
	if backend != "" && backend != "local" {
		// Host reads are restricted to profile media when the session's
		// terminal lives outside this process's filesystem.
		allowed := false
		for _, name := range []string{"cache/images", "images", "cache/vision", "temp_vision_images"} {
			root := filepath.Join(profile, name)
			if pathUnder(candidate, root) && pathUnder(resolveExistingOrJoin(candidate), filepath.Join(mustReal(profile), name)) {
				allowed = true
				break
			}
		}
		if !allowed {
			return "", "Read denied: media is outside this session's host image directories."
		}
	}
	if err := checkVisionLocalPath(file, env); err != "" {
		return "", err
	}
	return candidate, ""
}

func readImageFile(path string, env Env) ([]byte, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if msg := checkVisionLocalPath(real, env); msg != "" {
		return nil, fmt.Errorf("%s", msg)
	}
	fd, err := unix.Open(real, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), real)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular image file")
	}
	if st.Size() > visionHostLimit {
		return nil, fmt.Errorf("media exceeds size limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, visionHostLimit+1))
	if len(data) > visionHostLimit {
		return nil, fmt.Errorf("media exceeds size limit")
	}
	return data, err
}

func decodeImageSource(source string) ([]byte, string) {
	header, payload, _ := strings.Cut(source, ",")
	if !strings.Contains(header, ";base64") {
		return nil, visionDataNotBase64
	}
	if len(payload)*3/4 > visionIngestLimit {
		return nil, "data: URL exceeds size limit"
	}
	if strings.ContainsAny(payload, "\r\n") {
		return nil, "invalid base64 in data: URL: Only base64 data is allowed"
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, "invalid base64 in data: URL: " + err.Error()
	}
	return data, ""
}

func visionDownloadTimeout(env Env) time.Duration {
	timeout := 30.
	if n, err := strconv.ParseFloat(os.Getenv("HERMES_VISION_DOWNLOAD_TIMEOUT"), 64); err == nil && n > 0 {
		timeout = n
	} else if cfg, err := config.LoadUser(filepath.Join(env.HermesHome, "config.yaml")); err == nil && cfg != nil {
		raw, _ := config.GetNested(cfg, []string{"auxiliary", "vision", "download_timeout"})
		if n, err := strconv.ParseFloat(fmt.Sprint(raw), 64); err == nil && n > 0 {
			timeout = n
		}
	}
	return time.Duration(timeout * float64(time.Second))
}

func checkedImageURL(raw string, env Env) string {
	if u, err := url.Parse(raw); err != nil || u.User != nil {
		return visionBlockedURL
	}
	if msg := checkVisionHTTP(raw); msg != "" {
		return msg
	}
	return websiteBlockReason(raw, env)
}

func fetchVisionImage(raw string, env Env, transport http.RoundTripper) ([]byte, error) {
	client := &http.Client{Transport: transport, Timeout: visionDownloadTimeout(env)}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return fmt.Errorf("too many image redirects")
		}
		if msg := checkedImageURL(req.URL.String(), env); msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return nil
	}
	defer client.CloseIdleConnections()
	for attempt := 0; attempt < 3; attempt++ {
		if msg := checkedImageURL(raw, env); msg != "" {
			return nil, fmt.Errorf("%s", msg)
		}
		req, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
		resp, err := client.Do(req)
		if err != nil {
			if resp != nil {
				return nil, fmt.Errorf("image redirect refused")
			}
			if attempt < 2 {
				continue
			}
			return nil, fmt.Errorf("image download failed")
		}
		if resp.StatusCode/100 != 2 {
			resp.Body.Close()
			if (resp.StatusCode == 429 || resp.StatusCode >= 500) && attempt < 2 {
				continue
			}
			return nil, fmt.Errorf("image download failed: HTTP %d", resp.StatusCode)
		}
		if resp.ContentLength > visionIngestLimit {
			resp.Body.Close()
			return nil, fmt.Errorf("media exceeds size limit")
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, visionIngestLimit+1))
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		if len(data) > visionIngestLimit {
			return nil, fmt.Errorf("media exceeds size limit")
		}
		return data, nil
	}
	return nil, fmt.Errorf("image download failed")
}
