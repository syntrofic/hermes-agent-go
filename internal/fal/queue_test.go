package fal_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/fal"
	"github.com/syntrofic/hermes-agent-go/internal/httpx/httpxtest"
)

func TestSubmitAndWaitHappyPath(t *testing.T) {
	srv := httpxtest.New(t)
	modelPath := "/fal-ai/flux-2/klein/9b"
	statusPath := "/fal-ai/flux-2/klein/9b/requests/req-1/status"
	resultPath := "/fal-ai/flux-2/klein/9b/requests/req-1"

	srv.Handle("POST", modelPath, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		if got := rec.Header.Get("Authorization"); got != "Key TESTONLY-fal-key" {
			t.Fatalf("auth=%q", got)
		}
		var body map[string]any
		_ = json.Unmarshal(rec.Body, &body)
		if body["prompt"] != "a red cube" {
			t.Fatalf("%v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"request_id":   "req-1",
			"status_url":   srv.URL + statusPath,
			"response_url": srv.URL + resultPath,
			"status":       "IN_QUEUE",
		})
	}))
	n := 0
	srv.Handle("GET", statusPath, httpxtest.Func(func(w http.ResponseWriter, r *http.Request, rec httpxtest.Request) {
		n++
		st := "IN_PROGRESS"
		if n >= 2 {
			st = "COMPLETED"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": st, "request_id": "req-1"})
	}))
	srv.Handle("GET", resultPath, httpxtest.JSON(http.StatusOK, map[string]any{
		"images": []any{map[string]any{"url": "https://example.test/out.png"}},
	}))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := fal.SubmitAndWait(ctx, "fal-ai/flux-2/klein/9b", fal.BuildTextToImagePayload("a red cube", "square", nil), fal.QueueOpts{
		BaseURL:   srv.URL,
		APIKey:    "TESTONLY-fal-key",
		PollEvery: 5 * time.Millisecond,
		MaxWait:   2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	imgs, _ := out["images"].([]any)
	if len(imgs) != 1 {
		t.Fatalf("%v", out)
	}
}

func TestSubmitAuthFailure(t *testing.T) {
	srv := httpxtest.New(t)
	srv.Handle("POST", "/m", httpxtest.JSON(http.StatusUnauthorized, map[string]any{"detail": "bad key"}))
	_, err := fal.SubmitAndWait(context.Background(), "m", map[string]any{"prompt": "x"}, fal.QueueOpts{
		BaseURL: srv.URL, APIKey: "TESTONLY-bad", PollEvery: time.Millisecond, MaxWait: time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("err=%v", err)
	}
}

func TestBuildEditAndI2VPayloads(t *testing.T) {
	seed := 7
	ed := fal.BuildEditPayload("p", []string{"https://a"}, &seed)
	if ed["prompt"] != "p" || ed["seed"].(int) != 7 {
		t.Fatalf("%v", ed)
	}
	urls, _ := ed["image_urls"].([]string)
	if len(urls) != 1 || urls[0] != "https://a" {
		t.Fatalf("%v", ed)
	}
	iv := fal.BuildImageToVideoPayload("move", "https://b", "9:16", 5)
	if iv["image_url"] != "https://b" || iv["duration"] != "5" || iv["aspect_ratio"] != "9:16" {
		t.Fatalf("%v", iv)
	}
}
