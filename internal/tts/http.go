package tts

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const audioResponseLimit = 16 << 20

type speechReply struct {
	status      int
	body        []byte
	contentType string
}

func (r speechReply) check(label, key string) error {
	if r.status >= 200 && r.status < 300 {
		return nil
	}
	detail := string(r.body)
	if key != "" {
		detail = strings.ReplaceAll(detail, key, "[redacted]")
	}
	return fmt.Errorf("%s: HTTP %d: %s", label, r.status, truncate(detail, 400))
}

func speechRequest(ctx context.Context, client *httpx.Client, endpoint string, headers map[string]string, body any) (speechReply, error) {
	var fail speechReply
	var err error
	if client == nil {
		client, err = httpx.New(httpx.Options{Timeout: 60 * time.Second})
		if err != nil {
			return fail, err
		}
	}
	method := http.MethodGet
	var reader io.Reader
	if body != nil {
		data, e := json.Marshal(body)
		if e != nil {
			return fail, e
		}
		method = http.MethodPost
		reader = bytes.NewReader(data)
	}
	req, err := client.NewRequest(ctx, method, endpoint, reader)
	if err != nil {
		return fail, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	// Some speech APIs authenticate via proprietary headers. Do not carry
	// those headers or the text to a redirect chosen by the upstream.
	httpClient := *client.HTTP
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := httpClient.Do(req)
	if err != nil {
		return fail, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, audioResponseLimit+1))
	if err != nil {
		return fail, err
	}
	if len(raw) > audioResponseLimit {
		return fail, fmt.Errorf("TTS response exceeds %d bytes", audioResponseLimit)
	}
	return speechReply{status: resp.StatusCode, body: raw, contentType: resp.Header.Get("Content-Type")}, nil
}

func saveAudio(path string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", fmt.Errorf("TTS generation produced no output")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	return path, nil
}
