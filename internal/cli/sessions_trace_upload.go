package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/config"
	"github.com/syntrofic/hermes-agent-go/internal/httpx"
	"github.com/syntrofic/hermes-agent-go/internal/store"
)

const noTraceToken = "Can't upload — no Hugging Face token is available. To set it up:\n\n" +
	"1. Create a token with WRITE access at https://huggingface.co/settings/tokens\n" +
	"   (New token -> type \"Write\" -> copy it).\n" +
	"2. Add it to your environment as HF_TOKEN (e.g. in ~/.hermes/.env):\n" +
	"     HF_TOKEN=hf_xxxxxxxxxxxxxxxxxxxx\n" +
	"3. Run /upload-trace again (or `hermes trace upload`)."

func uploadSessionTrace(c *Ctx, db *store.DB, id string) int {
	var token string
	for _, key := range []string{"HF_TOKEN", "HUGGINGFACE_HUB_TOKEN", "HUGGING_FACE_HUB_TOKEN", "HUGGINGFACE_TOKEN"} {
		v, _ := config.GetEnvValue(key)
		if token = strings.TrimSpace(v); token != "" {
			break
		}
	}
	if token == "" {
		fmt.Fprintln(c.Stdout, noTraceToken)
		return 0
	}
	if _, err := traceFilename(id); err != nil {
		return sessionExportError(c, err)
	}
	messages, model, err := db.TraceConversation(id)
	if err != nil {
		fmt.Fprintf(c.Stdout, "Could not load session %s: %v\n", id, err)
		return 0
	}
	if len(messages) == 0 {
		fmt.Fprintln(c.Stdout, "No transcript to upload for this session yet.")
		return 0
	}
	body, err := store.BuildTraceJSONL(messages, id, model, !boolArg(c, "no_redact"))
	if errors.Is(err, store.ErrTraceRedaction) {
		fmt.Fprintln(c.Stdout, "Trace upload blocked: secret redaction failed, so the transcript may still contain credentials or other sensitive data. Fix the redactor or rerun with --no-redact only after manually reviewing the transcript.")
		return 0
	}
	if err != nil {
		return sessionExportError(c, err)
	}
	if body == "" {
		fmt.Fprintln(c.Stdout, "No transcript content to upload for this session.")
		return 0
	}
	endpoint := strings.TrimRight(os.Getenv("HF_ENDPOINT"), "/")
	if endpoint == "" {
		endpoint = "https://huggingface.co"
	}
	fmt.Fprintln(c.Stdout, postTrace(endpoint, token, id, body, boolArg(c, "public")))
	return 0
}

type traceHub struct {
	client *httpx.Client
	origin *url.URL
	token  string
}

const lfsJSON = "application/vnd.git-lfs+json"

func (h traceHub) request(method, path, mime string, body []byte, result any) (http.Header, error) {
	req, err := h.client.NewRequest(context.Background(), method, path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("invalid Hub request")
	}
	// Hub responses can name a pre-signed object-store URL. Do not forward
	// the Hugging Face token or disclose a signed URL in error messages.
	same := req.URL.Scheme == h.origin.Scheme && strings.EqualFold(req.URL.Host, h.origin.Host)
	if !same && req.URL.Scheme != "https" {
		return nil, errors.New("invalid object-store URL")
	}
	if same {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if mime != "" {
		req.Header.Set("Content-Type", mime)
	}
	if mime == lfsJSON {
		req.Header.Set("Accept", mime)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, errors.New("Hub request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict && path == "/api/repos/create" {
		return resp.Header, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	if result != nil {
		if err = json.NewDecoder(resp.Body).Decode(result); err != nil {
			return nil, errors.New("invalid Hub response")
		}
	} else {
		_, err = io.Copy(io.Discard, resp.Body)
	}
	return resp.Header, err
}

func (h traceHub) post(path, mime string, payload, result any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = h.request(http.MethodPost, path, mime, body, result)
	return err
}

// postTrace follows huggingface_hub's whoami/create_repo/upload_file wire
// protocol. Only the explicit --upload path reaches the network.
func postTrace(endpoint, token, id, body string, public bool) string {
	const failed = "Upload to Hugging Face failed: "
	client, err := httpx.New(httpx.Options{BaseURL: endpoint, Timeout: 5 * time.Minute, MaxBodyBytes: httpx.DefaultMaxBodyBytes})
	if err != nil {
		return failed + "invalid Hub endpoint"
	}
	client.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.HTTP.CloseIdleConnections()
	origin, _ := url.Parse(endpoint)
	h := traceHub{client, origin, token}
	var who struct{ Name string }
	if _, err = h.request(http.MethodGet, "/api/whoami-v2", "", nil, &who); err != nil {
		return "Your Hugging Face token was rejected (whoami failed). Make sure it has WRITE access and isn't expired."
	}
	if who.Name == "" || strings.ContainsAny(who.Name, "/\\?#%") || who.Name == "." || who.Name == ".." {
		return "Could not resolve your Hugging Face username from the token."
	}
	repo := who.Name + "/hermes-traces"
	visibility := "private"
	if public {
		visibility = "public"
	}
	err = h.post("/api/repos/create", "application/json", map[string]string{
		"name": "hermes-traces", "organization": who.Name, "type": "dataset", "visibility": visibility,
	}, nil)
	if err != nil {
		return fmt.Sprintf("Could not create/access dataset %s: %v", repo, err)
	}
	path := "sessions/" + id + ".jsonl"
	root := "/api/datasets/" + repo
	var pre struct {
		Files []struct {
			Path, UploadMode string
			ShouldIgnore     bool
		}
	}
	err = h.post(root+"/preupload/main", "application/json", map[string]any{"files": []any{map[string]any{
		"path": path, "sample": []byte(body[:min(512, len(body))]), "size": len(body),
	}}}, &pre)
	if err != nil {
		return failed + err.Error()
	}
	if len(pre.Files) != 1 || pre.Files[0].Path != path || pre.Files[0].ShouldIgnore {
		return failed + "Hub did not accept the trace path"
	}
	key := "file"
	value := map[string]any{"path": path}
	switch pre.Files[0].UploadMode {
	case "regular":
		value["encoding"] = "base64"
		value["content"] = base64.StdEncoding.EncodeToString([]byte(body))
	case "lfs":
		key = "lfsFile"
		oid := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))
		if err = h.uploadLFS(repo, oid, []byte(body)); err != nil {
			return failed + err.Error()
		}
		value["algo"], value["oid"], value["size"] = "sha256", oid, len(body)
	default:
		return failed + "invalid upload mode"
	}
	var commit bytes.Buffer
	encoder := json.NewEncoder(&commit)
	if err = encoder.Encode(map[string]any{"key": "header", "value": map[string]string{"summary": "add session trace " + id, "description": ""}}); err != nil {
		return failed + err.Error()
	}
	if err = encoder.Encode(map[string]any{"key": key, "value": value}); err != nil {
		return failed + err.Error()
	}
	if _, err = h.request(http.MethodPost, root+"/commit/main", "application/x-ndjson", commit.Bytes(), nil); err != nil {
		return failed + err.Error()
	}
	link := "https://huggingface.co/datasets/" + repo
	return "Uploaded -> " + link + "/blob/main/" + path + "\nView in the trace viewer: " + link
}

type traceLFSAction struct {
	Href   string
	Header map[string]string
}

func (h traceHub) uploadLFS(repo, oid string, body []byte) error {
	obj := map[string]any{"oid": oid, "size": len(body)}
	var response struct {
		Objects []struct {
			OID     string
			Error   any
			Actions map[string]traceLFSAction
		}
	}
	err := h.post("/datasets/"+repo+".git/info/lfs/objects/batch", lfsJSON, map[string]any{
		"operation": "upload", "transfers": []string{"basic", "multipart"}, "hash_algo": "sha256",
		"objects": []any{obj}, "ref": map[string]string{"name": "main"},
	}, &response)
	if err != nil {
		return err
	}
	if len(response.Objects) != 1 || response.Objects[0].OID != oid || response.Objects[0].Error != nil {
		return errors.New("invalid LFS response")
	}
	actions := response.Objects[0].Actions
	if len(actions) == 0 {
		return nil
	} // already present
	up := actions["upload"]
	if up.Href == "" {
		return errors.New("missing LFS URL")
	}
	if raw := up.Header["chunk_size"]; raw != "" {
		size, err := strconv.Atoi(raw)
		if err != nil || size <= 0 {
			return errors.New("invalid LFS chunk size")
		}
		var parts []any
		for start := 0; start < len(body); {
			n := len(parts) + 1
			target := up.Header[strconv.Itoa(n)]
			if target == "" {
				return errors.New("missing LFS part URL")
			}
			end := start + min(size, len(body)-start)
			headers, err := h.request(http.MethodPut, target, "", body[start:end], nil)
			if err != nil {
				return err
			}
			etag := headers.Get("ETag")
			if etag == "" {
				return errors.New("missing LFS part ETag")
			}
			parts = append(parts, map[string]any{"partNumber": n, "etag": etag})
			start = end
		}
		if err = h.post(up.Href, lfsJSON, map[string]any{"oid": oid, "parts": parts}, nil); err != nil {
			return err
		}
	} else if _, err = h.request(http.MethodPut, up.Href, "", body, nil); err != nil {
		return err
	}
	if verify := actions["verify"]; verify.Href != "" {
		return h.post(verify.Href, lfsJSON, obj, nil)
	}
	return nil
}
