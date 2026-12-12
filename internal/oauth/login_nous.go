package oauth

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// LoginNousOpts configures Nous Portal device-code login.
type LoginNousOpts struct {
	Observer         DeviceObserver
	Store            *Store
	HTTP             *http.Client
	PortalBaseURL    string // default DefaultNousPortalURL
	InferenceBaseURL string
	ClientID         string // default DefaultNousClientID
	Scope            string
	DeviceCodeURL    string // override portal+/api/oauth/device/code (tests)
	TokenURL         string // override portal+/api/oauth/token (tests)
	Timeout          time.Duration
	Out              io.Writer
	Clock            DeviceClock
	Cancelled        func() bool
	Now              time.Time
}

// LoginNous runs the Nous device-code flow and saves auth.json providers.nous.
func LoginNous(ctx context.Context, opt LoginNousOpts) (LoginResult, error) {
	var zero LoginResult
	store := opt.Store
	if store == nil {
		store = DefaultStore()
	}
	portal := strings.TrimRight(firstNonEmpty(opt.PortalBaseURL, DefaultNousPortalURL), "/")
	inference := strings.TrimRight(firstNonEmpty(opt.InferenceBaseURL, DefaultNousInferenceURL), "/")
	clientID := firstNonEmpty(opt.ClientID, DefaultNousClientID)
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	client := opt.HTTP
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	deviceURL := firstNonEmpty(opt.DeviceCodeURL, portal+"/api/oauth/device/code")
	tokenURL := firstNonEmpty(opt.TokenURL, portal+"/api/oauth/token")

	if opt.Out != nil {
		fmt.Fprintf(opt.Out, "Starting Hermes login via Nous Portal...\nPortal: %s\n", portal)
	}
	dc, err := RequestDeviceCode(ctx, RequestDeviceCodeOpts{
		URL: deviceURL, ClientID: clientID, Scope: opt.Scope, Timeout: timeout, HTTP: client,
	})
	if err != nil {
		return zero, NewAuthError(err.Error(), "nous", "device_code_request_failed", false)
	}
	opt.Observer.prompt(dc.VerificationURL(), dc.UserCode, dc.ExpiresIn, dc.Interval)
	if opt.Out != nil {
		_, _ = io.WriteString(opt.Out, FormatDeviceInstructions(dc.VerificationURL(), dc.UserCode))
		fmt.Fprintf(opt.Out, "Waiting for approval (polling every %ds)...\n", maxInt(1, dc.Interval))
	}
	payload, err := PollDeviceToken(DevicePollOptions{
		ExpiresIn: dc.ExpiresIn, PollInterval: dc.Interval, Clock: opt.Clock, Cancelled: opt.Cancelled,
		Post: func() (*http.Response, error) {
			form := url.Values{}
			form.Set("grant_type", DeviceCodeGrantType)
			form.Set("client_id", clientID)
			form.Set("device_code", dc.DeviceCode)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "application/json")
			return client.Do(req)
		},
		ValidateSuccess: func(m map[string]any) error {
			if strings.TrimSpace(strOf(m["access_token"])) == "" {
				return NewAuthError("Nous device-code token response missing access_token.", "nous", "nous_device_token_invalid", false)
			}
			return nil
		},
		OnError: func(_ *http.Response, errPayload map[string]any) error {
			desc := firstNonEmpty(strOf(errPayload["error_description"]), strOf(errPayload["error"]), "token polling failed")
			return NewAuthError("Nous device-code token polling failed: "+desc, "nous", "nous_device_token_failed", false)
		},
		OnNonJSONError: func(_ *http.Response) error {
			return NewAuthError("Nous device-code token polling returned a non-JSON error response.", "nous", "nous_device_token_failed", false)
		},
		OnTimeout: func() error {
			return NewAuthError(
				"Timed out waiting for device authorization.\n"+
					"  Portal sign-in is required before the device code can be approved.\n"+
					"  Portal login: "+portal+"/login",
				"nous", "device_code_timeout", true)
		},
	})
	if err != nil {
		return zero, err
	}
	now := opt.Now
	if now.IsZero() {
		now = time.Now()
	}
	at := strOf(payload["access_token"])
	rt := strOf(payload["refresh_token"])
	expiresIn := intField(payload["expires_in"], 3600)
	if inf := strOf(payload["inference_base_url"]); inf != "" {
		inference = strings.TrimRight(inf, "/")
	}
	state := pyval.NewMap()
	state.Set("portal_base_url", portal)
	state.Set("inference_base_url", inference)
	state.Set("client_id", clientID)
	state.Set("access_token", at)
	if rt != "" {
		state.Set("refresh_token", rt)
	}
	state.Set("token_type", firstNonEmpty(strOf(payload["token_type"]), "Bearer"))
	state.Set("obtained_at", UTCNowZ(now))
	state.Set("grant_obtained_at", UTCNowZ(now))
	state.Set("expires_at", UTCNowZ(now.Add(time.Duration(expiresIn)*time.Second)))
	state.Set("expires_in", expiresIn)
	if err := opt.Observer.save(store, "nous", state); err != nil {
		return zero, err
	}
	return LoginResult{Provider: "nous", Source: "device_code", BaseURL: inference}, nil
}
