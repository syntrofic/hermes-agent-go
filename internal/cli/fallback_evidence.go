package cli

import (
	"net"
	"regexp"
	"strings"

	"github.com/syntrofic/hermes-agent-go/internal/provider"
)

var fallbackPublisher = regexp.MustCompile(`^(?:projects/[^/]+/locations/[^/]+/)?publishers/([^/]+)/models/`)
var fallbackSnapshot = regexp.MustCompile(`^(?:-\d{4}-?\d{2}-?\d{2}|-\d{4}|-latest)?$`)

func fallbackModelMatches(requested, returned string) bool {
	if returned == "" {
		return true
	}
	canonical := func(s string) string {
		return fallbackPublisher.ReplaceAllString(strings.TrimSpace(strings.ToLower(s)), "$1/")
	}
	want, wantTag, _ := strings.Cut(canonical(requested), ":")
	got, gotTag, _ := strings.Cut(canonical(returned), ":")
	if gotTag != "" && gotTag != wantTag {
		return false
	}
	if !strings.Contains(want, "/") || !strings.Contains(got, "/") {
		want = want[strings.LastIndex(want, "/")+1:]
		got = got[strings.LastIndex(got, "/")+1:]
	}
	suffix, ok := strings.CutPrefix(got, want)
	return ok && fallbackSnapshot.MatchString(suffix)
}

func fallbackUsesModelEvidence(runtime provider.Runtime) bool {
	host := provider.Hostname(runtime.BaseURL)
	ip := net.ParseIP(host)
	model := strings.ToLower(runtime.Model)
	if runtime.APIMode != provider.APIModeChat || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || host == "localhost" || strings.HasSuffix(host, ".local") || runtime.Provider == "azure-foundry" {
		return false
	}
	if authContains("."+host+".", ".openai.azure.", ".services.ai.azure.", ".cognitiveservices.azure.") {
		return false
	}
	return !strings.HasPrefix(model, "arn:") && !strings.HasPrefix(model, "openrouter/auto") && !strings.Contains(model, "@preset/")
}
