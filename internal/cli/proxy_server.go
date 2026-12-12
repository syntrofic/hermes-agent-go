package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func proxyHost(raw string) string {
	host := strings.TrimRight(strings.ToLower(raw), ".")
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return host
}

func proxyAuthority(raw string) (string, string) {
	if raw == "" || strings.ContainsAny(raw, "@/\\?# \t\r\n") {
		return "", ""
	}
	u, err := url.Parse("//" + raw)
	if err != nil || u.Hostname() == "" {
		return "", ""
	}
	port := 80
	if n := u.Port(); n != "" {
		port, err = strconv.Atoi(n)
		if err != nil || port < 1 || port > 65535 {
			return "", ""
		}
	}
	return proxyHost(u.Hostname()), strconv.Itoa(port)
}

// Refuse DNS-rebound requests even on GET, where browsers can omit Origin.
func proxyLocalError(r *http.Request, bound string) string {
	host, port := proxyAuthority(r.Host)
	wildcard := bound == "" || net.ParseIP(bound).IsUnspecified()
	if host == "" || !wildcard && host != bound && host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return "host_not_allowed"
	}
	if origins := r.Header.Values("Origin"); len(origins) != 0 {
		scheme, rest, ok := strings.Cut(strings.TrimSpace(origins[0]), "://")
		h, p := proxyAuthority(rest)
		if wildcard || len(origins) != 1 || !ok || !strings.EqualFold(scheme, "http") || host != h || port != p {
			return "origin_not_allowed"
		}
	}
	if sites := r.Header.Values("Sec-Fetch-Site"); len(sites) != 0 {
		site := strings.ToLower(strings.TrimSpace(sites[0]))
		if len(sites) != 1 || site != "none" && (wildcard || site != "same-origin") {
			return "origin_not_allowed"
		}
	}
	return ""
}

func proxyError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": message, "type": code, "code": code}})
}

func proxyHeaders(h http.Header) http.Header {
	copy := h.Clone()
	for _, value := range h.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			copy.Del(strings.TrimSpace(token))
		}
	}
	for _, key := range []string{"Host", "Connection", "Content-Length", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "Te", "Trailer", "Trailers", "Transfer-Encoding", "Upgrade", "Authorization", "Cookie", "Set-Cookie", "X-Api-Key", "Api-Key", "X-Goog-Api-Key"} {
		copy.Del(key)
	}
	return copy
}

func (a proxyAdapter) handler(host string) http.Handler {
	bound := proxyHost(strings.Trim(host, "[]"))
	paths := []string{"/chat/completions", "/completions", "/embeddings", "/models"}
	if a.name == "xai" {
		paths = append(paths, "/responses")
	}
	client := &http.Client{
		Transport:     &http.Transport{DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 300 * time.Second, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := proxyLocalError(r, bound); code != "" {
			proxyError(w, 403, code, "Request refused: browser requests and foreign Host names are not accepted by this proxy.")
			return
		}
		if r.URL.Path == "/health" && (r.Method == "GET" || r.Method == "HEAD") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "upstream": a.display, "authenticated": a.authenticated()})
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/v1/") {
			http.NotFound(w, r)
			return
		}
		path := "/" + strings.TrimLeft(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
		if !slices.Contains(paths, path) {
			proxyError(w, 404, "path_not_allowed", "Path /v1"+path+" is not forwarded by this proxy. Allowed: "+strings.Join(paths, ", "))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 10_000_000))
		if err != nil {
			proxyError(w, 413, "request_too_large", "Request body exceeds 10000000 bytes.")
			return
		}
		cred, err := a.credential(0, "")
		if err != nil {
			proxyError(w, 401, "upstream_auth_failed", errProxyAuth.Error())
			return
		}
		for attempt := 0; attempt < 2; attempt++ {
			req, err := http.NewRequestWithContext(r.Context(), r.Method, cred.base+path, bytes.NewReader(body))
			if err != nil {
				proxyError(w, 502, "upstream_unreachable", "Invalid upstream URL.")
				return
			}
			req.URL.RawQuery = r.URL.RawQuery
			req.Header = proxyHeaders(r.Header)
			req.Header.Del("Accept-Encoding")
			req.Header.Set("Authorization", "Bearer "+cred.bearer)
			resp, err := client.Do(req)
			if err != nil {
				var network net.Error
				if errors.As(err, &network) && network.Timeout() {
					proxyError(w, 504, "upstream_timeout", "upstream request timed out")
				} else {
					proxyError(w, 502, "upstream_unreachable", "upstream connection failed")
				}
				return
			}
			if attempt == 0 && (resp.StatusCode == 401 || resp.StatusCode == 429) {
				if next, err := a.credential(resp.StatusCode, cred.bearer); err == nil && next.bearer != cred.bearer {
					resp.Body.Close()
					cred = next
					continue
				}
			}
			defer resp.Body.Close()
			for key, values := range proxyHeaders(resp.Header) {
				for _, v := range values {
					if !strings.Contains(v, cred.bearer) {
						w.Header().Add(key, v)
					}
				}
			}
			w.WriteHeader(resp.StatusCode)
			if strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
				streamProxyEvents(w, resp.Body)
			} else {
				_, _ = io.Copy(w, resp.Body)
			}
			return
		}
	})
}

// Relay each transport chunk immediately. Observing a bounded copy only for
// terminal SSE events keeps a long completion from accumulating in memory.
func streamProxyEvents(w http.ResponseWriter, source io.Reader) {
	buffer := make([]byte, 32<<10)
	var tracker proxySSE
	flush, _ := w.(http.Flusher)
	for {
		n, err := source.Read(buffer)
		if n != 0 {
			tracker.feed(buffer[:n])
			if _, e := w.Write(buffer[:n]); e != nil {
				return
			}
			if flush != nil {
				flush.Flush()
			}
		}
		if err != nil {
			if err == io.EOF && tracker.shouldAppend() {
				_, _ = io.WriteString(w, "data: [DONE]\n\n")
			}
			return
		}
	}
}

type proxySSE struct {
	line, event       []byte
	blocked, finished bool
}

func (s *proxySSE) feed(data []byte) {
	for len(data) != 0 && !s.blocked {
		part, rest, ok := bytes.Cut(data, []byte("\n"))
		if len(s.line)+len(part)+len(s.event) > 1<<20 {
			s.blocked = true
			return
		}
		s.line = append(s.line, part...)
		if !ok {
			return
		}
		line := bytes.TrimSuffix(s.line, []byte("\r"))
		if len(line) == 0 {
			s.dispatch()
		} else if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			s.event = append(s.event, bytes.TrimSpace(value)...)
			s.event = append(s.event, '\n')
		}
		s.line = s.line[:0]
		data = rest
	}
}
func (s *proxySSE) dispatch() {
	event := bytes.TrimSpace(s.event)
	s.event = s.event[:0]
	if len(event) == 0 {
		return
	}
	var raw any
	if string(event) == "[DONE]" || json.Unmarshal(event, &raw) != nil {
		s.blocked = true
		return
	}
	obj, _ := raw.(map[string]any)
	if obj["error"] != nil {
		s.blocked = true
		return
	}
	switch obj["lastOne"] {
	case true, float64(1), "true":
		s.finished = true
	}
	choices, _ := obj["choices"].([]any)
	for _, v := range choices {
		choice, _ := v.(map[string]any)
		if finish := choice["finish_reason"]; finish != nil {
			reason, _ := finish.(string)
			if strings.EqualFold(reason, "error") || strings.EqualFold(reason, "provider_error") {
				s.blocked = true
				return
			}
			s.finished = true
		}
	}
}
func (s *proxySSE) shouldAppend() bool {
	s.feed([]byte("\n\n"))
	return s.finished && !s.blocked
}
