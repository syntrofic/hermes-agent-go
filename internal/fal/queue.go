// Package fal is the Go FAL.ai queue client used by image_generate (and later video).
// Official Python uses fal_client.SyncClient; this speaks the same queue REST:
// POST {base}/{model} → status poll → GET response_url.
package fal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/httpx"
)

const (
	DefaultQueueBase = "https://queue.fal.run"
	DefaultPollEvery = 100 * time.Millisecond // tests; production can raise toward 2s
)

// QueueOpts configures a queue submit+wait.
type QueueOpts struct {
	// BaseURL defaults to DefaultQueueBase. Tests point at httpxtest.
	BaseURL string
	APIKey  string
	// PollEvery defaults to DefaultPollEvery.
	PollEvery time.Duration
	// HTTP overrides the httpx client (tests).
	HTTP *httpx.Client
	// Now is for tests; nil → time.Now.
	Now func() time.Time
	// MaxWait caps total poll time; 0 → 120s.
	MaxWait time.Duration
}

// SubmitResult is the JSON body from a completed queue job.
type SubmitResult map[string]any

// SubmitAndWait posts arguments for modelID and waits until COMPLETED.
func SubmitAndWait(ctx context.Context, modelID string, arguments map[string]any, opts QueueOpts) (SubmitResult, error) {
	modelID = strings.Trim(strings.TrimSpace(modelID), "/")
	if modelID == "" {
		return nil, fmt.Errorf("fal: model id is required")
	}
	key := strings.TrimSpace(opts.APIKey)
	if key == "" {
		return nil, fmt.Errorf("fal: API key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		base = DefaultQueueBase
	}
	poll := opts.PollEvery
	if poll <= 0 {
		poll = DefaultPollEvery
	}
	maxWait := opts.MaxWait
	if maxWait <= 0 {
		maxWait = 120 * time.Second
	}
	client := opts.HTTP
	if client == nil {
		c, err := httpx.New(httpx.Options{Timeout: -1}) // stream/poll; per-request contexts bound waits
		if err != nil {
			return nil, err
		}
		client = c
	}

	payload, err := json.Marshal(arguments)
	if err != nil {
		return nil, err
	}
	submitURL := base + "/" + modelID
	req, err := client.NewRequest(ctx, http.MethodPost, submitURL, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Key "+key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fal submit: %w", err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fal submit: HTTP %d: %s", resp.StatusCode, truncate(string(body), 400))
	}
	var submitted map[string]any
	if err := json.Unmarshal(body, &submitted); err != nil {
		return nil, fmt.Errorf("fal submit decode: %w", err)
	}
	statusURL := strField(submitted, "status_url")
	responseURL := strField(submitted, "response_url")
	requestID := strField(submitted, "request_id")
	if statusURL == "" {
		// Some gateways return the result inline.
		if _, ok := submitted["images"]; ok {
			return SubmitResult(submitted), nil
		}
		return nil, fmt.Errorf("fal submit: missing status_url (request_id=%s)", requestID)
	}
	if responseURL == "" {
		responseURL = strings.Replace(statusURL, "/status", "", 1)
	}

	deadline := time.Now().Add(maxWait)
	if opts.Now != nil {
		deadline = opts.Now().Add(maxWait)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		now := time.Now()
		if opts.Now != nil {
			now = opts.Now()
		}
		if now.After(deadline) {
			return nil, fmt.Errorf("fal: timed out waiting for request_id=%s", requestID)
		}
		stReq, err := client.NewRequest(ctx, http.MethodGet, statusURL, nil)
		if err != nil {
			return nil, err
		}
		stReq.Header.Set("Authorization", "Key "+key)
		stResp, err := client.Do(stReq)
		if err != nil {
			return nil, fmt.Errorf("fal status: %w", err)
		}
		stBody, _ := io.ReadAll(io.LimitReader(stResp.Body, 1<<20))
		_ = stResp.Body.Close()
		if stResp.StatusCode < 200 || stResp.StatusCode >= 300 {
			return nil, fmt.Errorf("fal status: HTTP %d: %s", stResp.StatusCode, truncate(string(stBody), 400))
		}
		var st map[string]any
		if err := json.Unmarshal(stBody, &st); err != nil {
			return nil, fmt.Errorf("fal status decode: %w", err)
		}
		status := strings.ToUpper(strField(st, "status"))
		switch status {
		case "COMPLETED":
			return fetchResponse(ctx, client, responseURL, key)
		case "FAILED", "ERROR", "CANCELLED":
			msg := strField(st, "error")
			if msg == "" {
				msg = truncate(string(stBody), 400)
			}
			return nil, fmt.Errorf("fal job %s: %s", status, msg)
		default:
			// IN_QUEUE / IN_PROGRESS
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(poll):
			}
		}
	}
}

func fetchResponse(ctx context.Context, client *httpx.Client, responseURL, key string) (SubmitResult, error) {
	req, err := client.NewRequest(ctx, http.MethodGet, responseURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Key "+key)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fal result: %w", err)
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fal result: HTTP %d: %s", resp.StatusCode, truncate(string(body), 400))
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("fal result decode: %w", err)
	}
	return SubmitResult(out), nil
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// AspectSize maps official landscape/square/portrait to FAL image_size presets.
func AspectSize(aspect string) string {
	switch strings.ToLower(strings.TrimSpace(aspect)) {
	case "square":
		return "square_hd"
	case "portrait":
		return "portrait_16_9"
	default:
		return "landscape_16_9"
	}
}

// DefaultModel is official DEFAULT_MODEL (flux-2 klein 9b).
const DefaultModel = "fal-ai/flux-2/klein/9b"

// BuildTextToImagePayload is the default-model whitelist payload.
func BuildTextToImagePayload(prompt, aspect string, seed *int) map[string]any {
	out := map[string]any{
		"prompt":                strings.TrimSpace(prompt),
		"image_size":            AspectSize(aspect),
		"num_inference_steps":   4,
		"output_format":         "png",
		"enable_safety_checker": false,
	}
	if seed != nil {
		out["seed"] = *seed
	}
	return out
}

// DefaultEditEndpoint is official flux-2 klein edit endpoint.
const DefaultEditEndpoint = "fal-ai/flux-2/klein/9b/edit"

// DefaultImageToVideoEndpoint is official pixverse v6 i2v.
const DefaultImageToVideoEndpoint = "fal-ai/pixverse/v6/image-to-video"

// BuildEditPayload is the default-model edit whitelist payload (image_urls + prompt).
func BuildEditPayload(prompt string, imageURLs []string, seed *int) map[string]any {
	out := map[string]any{
		"prompt":                strings.TrimSpace(prompt),
		"image_urls":            append([]string(nil), imageURLs...),
		"num_inference_steps":   4,
		"output_format":         "png",
		"enable_safety_checker": false,
	}
	if seed != nil {
		out["seed"] = *seed
	}
	return out
}

// BuildImageToVideoPayload is pixverse-style i2v payload.
func BuildImageToVideoPayload(prompt, imageURL, aspect string, duration int) map[string]any {
	out := map[string]any{
		"prompt":    strings.TrimSpace(prompt),
		"image_url": strings.TrimSpace(imageURL),
	}
	if aspect != "" {
		out["aspect_ratio"] = aspect
	}
	if duration > 0 {
		out["duration"] = fmt.Sprintf("%d", duration)
	}
	return out
}
