package tts

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	DefaultEdgeVoice       = "en-US-AriaNeural"
	edgeTrustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4"
	edgeWindowsEpochOffset = 11644473600
	edgeWSSURL             = "wss://api.msedgeservices.com/tts/cognitiveservices/websocket/v1"
	edgeSecMSGECVersion    = "1-155.0.4283.45"
	edgeChromiumVersion    = "155.0.0.0"
	edgeOutputMP3          = "audio-24khz-48kbitrate-mono-mp3"
)

var edgeClockSkewNs atomic.Int64

// EdgeOpts configures Microsoft Edge online TTS (no API key).
type EdgeOpts struct {
	Voice, Rate string // Rate like "+0%" / "+50%" (from speed)
	WSSURL      string // injectable; defaults to production Edge endpoint
}

// SynthesizeEdge speaks text via the Edge Cognitiveservices websocket and writes MP3 bytes.
func SynthesizeEdge(ctx context.Context, text, outputPath string, opts EdgeOpts) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("tts: text is required")
	}
	voice := strings.TrimSpace(opts.Voice)
	if voice == "" {
		voice = DefaultEdgeVoice
	}
	rate := strings.TrimSpace(opts.Rate)
	if rate == "" {
		rate = "+0%"
	}
	wss := strings.TrimSpace(opts.WSSURL)
	if wss == "" {
		wss = edgeWSSURL
	}

	audio, err := edgeSession(ctx, wss, text, voice, rate)
	if err != nil {
		return "", err
	}
	if len(audio) == 0 {
		return "", fmt.Errorf("tts edge: empty audio")
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(outputPath, audio, 0o600); err != nil {
		return "", err
	}
	return outputPath, nil
}

func edgeSession(ctx context.Context, wssBase, text, voice, rate string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		conn, err := edgeConnect(ctx, wssBase)
		if err != nil {
			lastErr = err
			continue
		}
		audio, err := edgeRun(ctx, conn, text, voice, rate)
		_ = conn.Close(websocket.StatusNormalClosure, "")
		if err == nil {
			return audio, nil
		}
		lastErr = err
		if attempt == 0 {
			continue
		}
	}
	return nil, lastErr
}

func edgeConnect(ctx context.Context, wssBase string) (*websocket.Conn, error) {
	now := time.Now().Add(time.Duration(edgeClockSkewNs.Load()))
	url := wssBase
	if !strings.Contains(url, "?") {
		url += "?"
	} else if !strings.HasSuffix(url, "&") && !strings.HasSuffix(url, "?") {
		url += "&"
	}
	url += "Ocp-Apim-Subscription-Key=" + edgeTrustedClientToken +
		"&Sec-MS-GEC=" + edgeSecMSGEC(now) +
		"&Sec-MS-GEC-Version=" + edgeSecMSGECVersion +
		"&ConnectionId=" + edgeRandomHex()

	hdr := http.Header{}
	hdr.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/"+edgeChromiumVersion+" Safari/537.36 Edg/"+edgeChromiumVersion)
	hdr.Set("Origin", "chrome-extension://jdiccldimpdaibmpdkjnbmckianbfold")
	hdr.Set("Pragma", "no-cache")
	hdr.Set("Cache-Control", "no-cache")

	conn, resp, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: hdr})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusForbidden {
			if d := resp.Header.Get("Date"); d != "" {
				if server, perr := http.ParseTime(d); perr == nil {
					edgeClockSkewNs.Store(int64(time.Until(server)))
				}
			}
		}
		if resp != nil {
			return nil, fmt.Errorf("tts edge: websocket handshake HTTP %d: %w", resp.StatusCode, err)
		}
		return nil, fmt.Errorf("tts edge: websocket dial: %w", err)
	}
	conn.SetReadLimit(8 << 20)
	return conn, nil
}

func edgeRun(ctx context.Context, conn *websocket.Conn, text, voice, rate string) ([]byte, error) {
	cfg := edgeSpeechConfigMessage(edgeOutputMP3)
	ssml := edgeSSMLMessage(edgeRandomHex(), edgeBuildSSML(text, voice, "+0Hz", rate, "+0%"))
	for _, msg := range []string{cfg, ssml} {
		if err := conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			return nil, fmt.Errorf("tts edge: write: %w", err)
		}
	}
	var audio []byte
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			if len(audio) > 0 {
				return audio, nil
			}
			return nil, fmt.Errorf("tts edge: read: %w", err)
		}
		switch typ {
		case websocket.MessageText:
			path, _ := edgeParseTextFrame(data)
			if path == "turn.end" {
				return audio, nil
			}
		case websocket.MessageBinary:
			path, body, err := edgeParseBinaryFrame(data)
			if err != nil {
				return nil, err
			}
			if path == "audio" && len(body) > 0 {
				audio = append(audio, body...)
			}
		}
	}
}

func edgeSecMSGEC(t time.Time) string {
	ticks := t.Unix() + edgeWindowsEpochOffset
	ticks -= ticks % 300
	sum := sha256.Sum256([]byte(strconv.FormatInt(ticks*10_000_000, 10) + edgeTrustedClientToken))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func edgeRandomHex() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func edgeTimestamp() string {
	return time.Now().UTC().Format("Mon Jan 02 2006 15:04:05 GMT+0000 (Coordinated Universal Time)")
}

func edgeSpeechConfigMessage(format string) string {
	return "X-Timestamp:" + edgeTimestamp() + "\r\n" +
		"Content-Type:application/json; charset=utf-8\r\n" +
		"Path:speech.config\r\n\r\n" +
		`{"context":{"synthesis":{"audio":{"metadataoptions":{"sentenceBoundaryEnabled":true,"wordBoundaryEnabled":true},"outputFormat":"` +
		format + `"}}}}`
}

func edgeSSMLMessage(requestID, ssml string) string {
	return "X-RequestId:" + requestID + "\r\n" +
		"Content-Type:application/ssml+xml\r\n" +
		"X-Timestamp:" + edgeTimestamp() + "\r\n" +
		"Path:ssml\r\n\r\n" + ssml
}

func edgeBuildSSML(text, voice, pitch, rate, volume string) string {
	esc := func(s string) string {
		r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
		return r.Replace(s)
	}
	return `<speak version="1.0" xmlns="http://www.w3.org/2001/10/synthesis" xmlns:mstts="https://www.w3.org/2001/mstts" xml:lang="en-US">` +
		`<voice name="` + esc(voice) + `">` +
		`<prosody pitch="` + esc(pitch) + `" rate="` + esc(rate) + `" volume="` + esc(volume) + `">` +
		esc(text) +
		`</prosody></voice></speak>`
}

func edgeParseTextFrame(data []byte) (path string, body []byte) {
	parts := strings.SplitN(string(data), "\r\n\r\n", 2)
	head := parts[0]
	if len(parts) == 2 {
		body = []byte(parts[1])
	}
	for _, line := range strings.Split(head, "\r\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && k == "Path" {
			return strings.TrimSpace(v), body
		}
	}
	return "", body
}

func edgeParseBinaryFrame(data []byte) (path string, body []byte, err error) {
	if len(data) < 2 {
		return "", nil, fmt.Errorf("tts edge: binary frame too short")
	}
	n := int(binary.BigEndian.Uint16(data))
	if len(data) < 2+n {
		return "", nil, fmt.Errorf("tts edge: binary frame headers truncated")
	}
	path, _ = edgeParseTextFrame(data[2 : 2+n])
	return path, data[2+n:], nil
}

// EdgeRateFromSpeed maps official speed [0.25,4] onto Edge Communicate rate kwarg.
func EdgeRateFromSpeed(speed float64) string {
	if speed <= 0 || speed == 1.0 {
		return "+0%"
	}
	pct := int((speed - 1.0) * 100)
	if pct >= 0 {
		return fmt.Sprintf("+%d%%", pct)
	}
	return fmt.Sprintf("%d%%", pct)
}
