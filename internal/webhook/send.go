package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DefaultTestPayload is _cmd_test's payload when --payload is empty.
const DefaultTestPayload = `{"test": true, "event_type": "test", "message": "Hello from hermes webhook test"}`

// Client is the HTTP client used for the test POST (tests may swap it).
var Client = &http.Client{Timeout: 10 * time.Second}

func mac(secret string, msg []byte) string {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(msg)
	return hex.EncodeToString(h.Sum(nil))
}

// TestSignatureHeaders is _test_signature_headers: sign like the route's pinned provider; generic
// and unpinned routes get timestamp-bound V2.
func TestSignatureHeaders(scheme any, secret string, body []byte, now time.Time) [][2]string {
	s, _ := scheme.(string)
	switch s {
	case "github":
		return [][2]string{{"X-Hub-Signature-256", "sha256=" + mac(secret, body)}, {"X-GitHub-Event", "test"}}
	case "linear":
		return [][2]string{{"Linear-Signature", mac(secret, body)}}
	case "gitlab":
		return [][2]string{{"X-Gitlab-Token", secret}, {"X-Gitlab-Event", "test"}}
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	return [][2]string{{"X-Webhook-Signature-V2", mac(secret, append([]byte(ts+"."), body...))}, {"X-Webhook-Timestamp", ts}}
}

// HTTPError is urllib.error.HTTPError's str().
type HTTPError struct {
	Code   int
	Reason string
}

func (e HTTPError) Error() string { return fmt.Sprintf("HTTP Error %d: %s", e.Code, e.Reason) }

// urlopenError renders a transport failure the way urllib's URLError str() reads.
func urlopenError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Timeout() {
		return errors.New("timed out")
	}
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("<urlopen error [Errno 111] Connection refused>")
	case errors.Is(err, syscall.ECONNRESET):
		return errors.New("[Errno 104] Connection reset by peer")
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsNotFound {
			return errors.New("<urlopen error [Errno -2] Name or service not known>")
		}
		return errors.New("<urlopen error [Errno -3] Temporary failure in name resolution>")
	}
	var op *net.OpError
	if errors.As(err, &op) {
		return fmt.Errorf("<urlopen error %v>", op.Err)
	}
	return fmt.Errorf("<urlopen error %v>", err)
}

// PostTest sends the signed test POST; returns (status, body) or the error _cmd_test prints.
func PostTest(rawURL string, payload []byte, headers [][2]string) (int, string, error) {
	req, err := http.NewRequest(http.MethodPost, rawURL, strings.NewReader(string(payload)))
	if err != nil {
		return 0, "", fmt.Errorf("<urlopen error %v>", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for _, h := range headers {
		req.Header.Set(h[0], h[1])
	}
	resp, err := Client.Do(req)
	if err != nil {
		return 0, "", urlopenError(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, "", urlopenError(err)
	}
	if resp.StatusCode >= 400 {
		reason := strings.TrimSpace(strings.TrimPrefix(resp.Status, strconv.Itoa(resp.StatusCode)))
		return 0, "", HTTPError{resp.StatusCode, reason}
	}
	return resp.StatusCode, string(body), nil
}
