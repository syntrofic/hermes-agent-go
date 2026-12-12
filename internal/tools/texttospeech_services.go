package tools

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/tts"
	"golang.org/x/sys/unix"
)

func (s speechConfig) persona() string {
	name := s.text("gemini", "persona_prompt_file")
	if name == "" || isNTNamespacePath(name) {
		return ""
	}
	path := expandPath(os.ExpandEnv(name), s.dir, "")
	real, err := resolvePotentialPath(path)
	if err != nil || getReadBlockError(path, real, Env{HermesHome: s.dir}) != "" {
		return ""
	}
	fd, err := unix.Open(real, unix.O_CLOEXEC|unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return ""
	}
	f := os.NewFile(uintptr(fd), real)
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil || !utf8.Valid(data) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
}

func (s speechConfig) service(speed float64) (tts.ServiceOptions, error) {
	env := func(k string) string { return strings.TrimSpace(os.Getenv(k)) }
	p := s.provider
	opts := tts.ServiceOptions{Provider: p, BaseURL: s.text(p, "base_url"), Model: s.text(p, "model"), Voice: s.text(p, "voice_id"), Speed: speed, MaxTextLength: s.maxLength()}
	if section, ok := s.value(p).(*pyval.Map); ok {
		opts.Fields = section.M
	}
	switch p {
	case "minimax":
		base, key, err := tts.MiniMaxCredentials(s.text(p, "region"), opts.BaseURL, env("MINIMAX_API_KEY"), env("MINIMAX_CN_API_KEY"))
		if err != nil {
			return opts, err
		}
		opts.BaseURL, opts.APIKey = base, key
		opts.GroupID = s.text(p, "group_id")
		if opts.GroupID == "" {
			opts.GroupID = env("MINIMAX_GROUP_ID")
		}
	case "mistral":
		opts.APIKey = env("MISTRAL_API_KEY")
		if opts.APIKey == "" {
			return opts, fmt.Errorf("MISTRAL_API_KEY not set. Get one at https://console.mistral.ai/")
		}
	case "xai":
		opts.APIKey = env("XAI_API_KEY")
		if opts.APIKey == "" {
			return opts, fmt.Errorf("No xAI credentials found. Configure xAI OAuth in `hermes model` or set XAI_API_KEY.")
		}
	case "gemini":
		opts.APIKey = env("GEMINI_API_KEY")
		if opts.APIKey == "" {
			opts.APIKey = env("GOOGLE_API_KEY")
		}
		if opts.APIKey == "" {
			return opts, fmt.Errorf("GEMINI_API_KEY not set. Get one at https://aistudio.google.com/app/apikey")
		}
		if opts.BaseURL == "" {
			opts.BaseURL = env("GEMINI_BASE_URL")
		}
		opts.Persona = s.persona()
		opts.Voice = s.text(p, "voice")
	case "deepinfra":
		opts.APIKey = env("DEEPINFRA_API_KEY")
		if opts.APIKey == "" {
			return opts, fmt.Errorf("DEEPINFRA_API_KEY not set. Run `hermes setup` to configure, or set the env var directly.")
		}
		if opts.BaseURL == "" {
			opts.BaseURL = env("DEEPINFRA_BASE_URL")
		}
		opts.Voice = s.text(p, "voice")
	default:
		return opts, fmt.Errorf("TTS provider %q is unavailable", p)
	}
	return opts, nil
}
