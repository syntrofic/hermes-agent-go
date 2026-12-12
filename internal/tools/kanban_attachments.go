package tools

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	kb "github.com/syntrofic/hermes-agent-go/internal/kanban"
)

func (c *boardCall) attachmentRows(completed bool) string {
	items, err := kb.ListAttachments(c.db, c.id)
	if err != nil {
		return c.failed(err)
	}
	rows := make([]map[string]any, 0, len(items))
	for _, a := range items {
		rows = append(rows, map[string]any{"id": a.ID, "filename": a.Filename, "content_type": a.ContentType, "size": a.Size, "uploaded_by": a.UploadedBy, "stored_path": a.StoredPath, "created_at": a.CreatedAt})
	}
	fields := map[string]any{"attachments": rows}
	if completed {
		fields["run_id"] = kb.LastTaskRunID(c.db, c.id)
	}
	return c.ok(fields)
}

func (c *boardCall) attachment() string {
	if c.name == "kanban_attachments" {
		if _, ok := kb.GetTask(c.db, c.id); !ok {
			return boardError("task " + c.id + " not found")
		}
		return c.attachmentRows(false)
	}
	name, ct := c.str("filename"), c.str("content_type")
	var data []byte
	var err error
	if c.name == "kanban_attach" {
		if strings.TrimSpace(name) == "" {
			return boardError("filename is required")
		}
		content := c.str("content_base64")
		if strings.TrimSpace(content) == "" {
			return boardError("content_base64 is required")
		}
		if len(content) > base64.StdEncoding.EncodedLen(kb.AttachmentMaxBytes) {
			return c.failed(kb.AttachmentTooLarge{LimitMB: kb.AttachmentMaxBytes >> 20})
		}
		data, err = base64.StdEncoding.DecodeString(content)
		if err != nil || strings.ContainsAny(content, "\r\n") {
			why := "Only base64 data is allowed"
			if !strings.ContainsAny(content, "\r\n") && strings.IndexFunc(content, func(r rune) bool {
				return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/=", r)
			}) < 0 {
				why = "Incorrect padding"
			}
			return boardError("content_base64 is not valid base64: " + why)
		}
	} else {
		raw := strings.TrimSpace(c.str("url"))
		if raw == "" {
			return boardError("url is required")
		}
		if name == "" {
			name = c.str("title")
		}
		if strings.TrimSpace(name) == "" {
			if parsed, err := url.Parse(raw); err == nil {
				p := parsed.EscapedPath()
				name, _ = url.PathUnescape(p[strings.LastIndex(p, "/")+1:])
				name = strings.TrimSpace(name)
			}
			if name == "" {
				name = "download"
			}
		}
		var fetched string
		data, fetched, err = fetchBoardAttachment(raw, kb.AttachmentMaxBytes)
		if err != nil {
			return c.failed(err)
		}
		if ct == "" {
			ct = fetched
		}
	}
	id, err := kb.StoreBoardAttachment(c.db, c.attachments, c.id, name, data, optBoardText(ct), optBoardText("agent"))
	if err != nil {
		return c.failed(err)
	}
	return c.ok(map[string]any{"attachment_id": id, "size": len(data)})
}

// Check the address selected at dial time as well as every redirect URL.
func fetchBoardAttachment(raw string, capBytes int64) ([]byte, string, error) {
	tr := publicMediaTransport()
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return readBoardURL(raw, capBytes, client, isSafeURL)
}

func readBoardURL(raw string, capBytes int64, client *http.Client, allowed func(string) bool) ([]byte, string, error) {
	current := raw
	for hop := 0; hop <= 5; hop++ {
		parsed, err := url.Parse(current)
		if err != nil {
			return nil, "", err
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return nil, "", fmt.Errorf("unsupported URL scheme '%s'; only http/https are allowed", parsed.Scheme)
		}
		if !allowed(current) {
			return nil, "", fmt.Errorf("URL blocked by SSRF protection (private/internal address): %s", current)
		}
		req, err := http.NewRequest(http.MethodGet, current, nil)
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", "hermes-kanban/attach")
		resp, err := client.Do(req)
		if err != nil {
			return nil, "", fmt.Errorf("failed to fetch %s: %w", raw, err)
		}
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			resp.Body.Close()
			if resp.Header.Get("Location") == "" {
				return nil, "", fmt.Errorf("redirect without Location header from %s", current)
			}
			dest, err := resp.Location()
			if err != nil {
				return nil, "", err
			}
			current = dest.String()
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 400 {
			return nil, "", fmt.Errorf("failed to fetch %s: %s", raw, resp.Status)
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, capBytes+1))
		if err != nil {
			return nil, "", err
		}
		if int64(len(data)) > capBytes {
			return nil, "", kb.AttachmentTooLarge{LimitMB: int(capBytes >> 20)}
		}
		ct, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		return data, strings.TrimSpace(ct), nil
	}
	return nil, "", fmt.Errorf("too many redirects fetching %s", raw)
}
