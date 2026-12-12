package tuigateway

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/syntrofic/hermes-agent-go/internal/clipboard"
	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/provider/chatcompletions"
	"github.com/syntrofic/hermes-agent-go/internal/store"
	"golang.org/x/sys/unix"
)

// Only authenticated, subscribed senders may stage bytes. The shared
// authority never reads a caller-supplied local image path or a clipboard.
func (c Conn) ownerImage(method string, id any, p map[string]any) any {
	if method != "image.attach_bytes" || c.OwnerCapabilities != nil && !c.OwnerCapabilities["session:submit"] {
		return refused(id, "permission_denied", "")
	}
	for field, v := range p {
		if _, ok := v.(string); !ok {
			return refused(id, "invalid_params", field)
		}
	}
	a := c.Authority
	key := strOrEmpty(p["session_id"])
	a.mu.Lock()
	session := a.sessions[key]
	subscribed := false
	if session != nil {
		_, subscribed = session.viewers[c.peer]
	}
	closed := a.closing || a.ctx.Err() != nil
	profile := a.Profile
	a.mu.Unlock()
	if closed {
		return refused(id, "gateway_draining", "")
	}
	if !subscribed {
		return refused(id, "permission_denied", "")
	}
	data, ext, code, _ := uploadedImage(p)
	mime := nativeImageTypes[ext]
	if code != 0 || mime == "" {
		return refused(id, "invalid_params", "content_base64")
	}
	dir, err := openImageDirectory(profile, true, true)
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	defer dir.Close()
	path, err := stageImage(dir, ext, data)
	if err != nil {
		return refused(id, "storage_unavailable", "")
	}
	name := filepath.Base(path)
	return OK(id, map[string]any{"attached": true, "path": path, "mime": mime, "name": name, "count": 1, "remainder": "", "text": "[User attached image: " + name + "]", "bytes": len(data)})
}

func mediaByteLimit(dir string) int64 {
	if cfg, err := config.LoadUser(filepath.Join(dir, "config.yaml")); err == nil && cfg != nil {
		if raw, ok := config.GetNested(cfg, []string{"gateway", "max_inbound_media_bytes"}); ok {
			n, err := strconv.ParseInt(fmt.Sprint(raw), 10, 64)
			if err == nil {
				return max(0, n)
			}
		}
	}
	return 128 << 20
}

// Open each path segment relative to its parent descriptor. Never traverse a
// symlink, wait on a FIFO or accept a hard-link alias for an unrelated file.
func openCachedImage(profile, name string) (*os.File, error) {
	if filepath.Base(name) != name || name == "." || name == ".." {
		return nil, os.ErrPermission
	}
	dir, err := openImageDirectory(profile, true, false)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	fd := int(dir.Fd())
	fileFD, err := unix.Openat(fd, name, unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_RDONLY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fileFD), name)
	st, err := file.Stat()
	if err == nil {
		stat, ok := st.Sys().(*syscall.Stat_t)
		if !ok || !st.Mode().IsRegular() || stat.Nlink != 1 {
			err = os.ErrPermission
		}
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func admissionImages(profile string, raw any, prior store.GatewayAdmission) ([]chatcompletions.Image, []store.GatewayMedia, string) {
	if raw == nil {
		return nil, nil, ""
	}
	items, ok := raw.([]any)
	invalid := func() ([]chatcompletions.Image, []store.GatewayMedia, string) { return nil, nil, "invalid_params" }
	if !ok || len(items) == 0 || len(items) > imageCountLimit {
		return invalid()
	}
	cache := filepath.Join(profile, "cache", "images")
	var total int64
	limit := mediaByteLimit(profile)
	missing := false
	media := make([]store.GatewayMedia, 0, len(items))
	images := make([]chatcompletions.Image, 0, len(items))
	for i, item := range items {
		fields, ok := item.(map[string]any)
		if !ok || len(fields) != 2 {
			return invalid()
		}
		path, _ := fields["path"].(string)
		mime, _ := fields["mime"].(string)
		if !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Dir(path) != cache {
			return invalid()
		}
		if mime != "image/png" && mime != "image/jpeg" && mime != "image/webp" && mime != "image/gif" {
			return invalid()
		}
		name := filepath.Base(path)
		f, err := openCachedImage(profile, name)
		// On a lost acknowledgement a disposable file may be gone. Reconcile
		// only with the very same principal, session and original upload.
		if errors.Is(err, os.ErrNotExist) && len(prior.Images) == len(items) && prior.Images[i].Name == name && prior.Images[i].MIME == mime {
			missing = true
			media = append(media, prior.Images[i])
			continue
		}
		if err != nil {
			return invalid()
		}
		maxBytes := int64(imageUploadLimit)
		if limit > 0 {
			maxBytes = min(maxBytes, limit-total)
		}
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		f.Close()
		if err != nil || int64(len(data)) > maxBytes || clipboard.MIME(data) != mime {
			return invalid()
		}
		if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
			return invalid()
		}
		total += int64(len(data))
		media = append(media, store.GatewayMedia{Name: name, MIME: mime, SHA256: fmt.Sprintf("%x", sha256.Sum256(data)), Size: int64(len(data))})
		if prior.ID == "" {
			images = append(images, chatcompletions.Image{MIME: mime, Base64: base64.StdEncoding.EncodeToString(data)})
		}
	}
	if missing {
		// If a file is gone, a digest alone cannot verify the whole batch.
		// Require the original names and MIME types for every item.
		for i, item := range media {
			if item.Name != prior.Images[i].Name || item.MIME != prior.Images[i].MIME {
				return invalid()
			}
		}
	}
	return images, media, ""
}

// Retried uploads may have a fresh staging filename. Idempotence compares
// the content, order and type of each attachment.
func admissionIdentity(params map[string]any, media []store.GatewayMedia) map[string]any {
	if len(media) == 0 {
		return params
	}
	identity := maps.Clone(params)
	refs := make([]map[string]any, len(media))
	for i, item := range media {
		refs[i] = map[string]any{"sha256": item.SHA256, "mime": item.MIME, "size": item.Size}
	}
	identity["attachments"] = refs
	return identity
}
