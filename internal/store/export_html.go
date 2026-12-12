package store

import (
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// Static stylesheet, document and JS from hermes_cli/session_export_html.py
// (v0.23.6). Dynamic text is escaped before insertion; no user JS or handlers.
//
//go:embed export_html.tmpl
var sessionHTMLTemplate string

var (
	exportEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	htmlChevron   = strings.Replace(htmlIconChevronRight, `class="`, `class="chevron `, 1)
)

func exportEscape(s string) string { return exportEscaper.Replace(s) }

// RenderSessionHTML emits a standalone transcript with a per-document CSP nonce.
func RenderSessionHTML(sessions []*pyval.Map) string {
	var nonce [16]byte
	rand.Read(nonce[:])
	return renderHTMLDocument(sessions, time.Now(), base64.RawURLEncoding.EncodeToString(nonce[:]))
}

func renderHTMLDocument(sessions []*pyval.Map, now time.Time, nonce string) string {
	if len(sessions) == 0 {
		return "<html><body><h1>No sessions to export.</h1></body></html>"
	}
	title := exportEscape(exportText(sessions[0].M["title"], "Hermes Session"))
	sidebar, margin, layout := "", "0", "layout-single"
	multi := len(sessions) > 1
	if multi {
		title = "Hermes Session Export"
		sidebar, margin, layout = htmlSidebar(sessions), "var(--sidebar-width)", "layout-multi"
	}
	views := make([]string, len(sessions))
	for i, s := range sessions {
		views[i] = htmlView(s, multi)
	}
	return strings.NewReplacer(
		"{page_title}", title, "{script_nonce}", nonce,
		"{main_margin}", margin, "{layout_class}", layout,
		"{sidebar_html}", sidebar, "{sessions_html}", strings.Join(views, "\n"),
		"{generated_at}", now.Format("2006-01-02 15:04:05"),
		"{space8}", strings.Repeat(" ", 8), "{space12}", strings.Repeat(" ", 12),
	).Replace(sessionHTMLTemplate)
}

func exportText(value any, fallback string) string {
	if value == nil || value == "" {
		return fallback
	}
	return pyval.Str(value)
}

func htmlTimestamp(value any) string {
	if s, ok := value.(string); ok {
		parsed, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return "N/A"
		}
		value = parsed
	}
	epoch, ok := CoerceEpoch(value)
	if !ok || epoch == 0 {
		return "N/A"
	}
	return time.UnixMicro(int64(math.RoundToEven(epoch * 1e6))).Local().Format("2006-01-02 15:04:05")
}

func htmlSidebar(sessions []*pyval.Map) string {
	var items strings.Builder
	for _, s := range sessions {
		id := exportText(s.M["id"], "N/A")
		title := []rune(exportText(s.M["title"], exportText(s.M["preview"], "Untitled Session")))
		if len(title) > 50 {
			title = append(title[:47], '.', '.', '.')
		}
		short := []rune(id)
		fmt.Fprintf(&items, `
            <a class="session-item" data-id="%s" href="#%s">
                <div class="session-item-title">%s</div>
                <div class="session-item-meta">
                    <span>%s</span>
                    <span>%s</span>
                </div>
            </a>
            `, exportEscape(id), strings.ReplaceAll(url.QueryEscape(id), "+", "%20"), exportEscape(string(title)),
			exportEscape(string(short[:min(8, len(short))])), strings.SplitN(htmlTimestamp(s.M["started_at"]), " ", 2)[0])
	}
	return fmt.Sprintf(`
        <aside class="sidebar">
            <div class="sidebar-header">
                <div class="sidebar-brand">
                    %s Hermes History
                </div>
                <div class="search-container">
                    %s
                    <input type="text" id="session-search" placeholder="Search sessions...">
                </div>
            </div>
            <div class="session-list">
                %s
            </div>
        </aside>
        `, htmlIconHermes, htmlIconSearch, items.String())
}

func htmlView(s *pyval.Map, multi bool) string {
	class := "session-view"
	if !multi {
		class += " active"
	}
	var system string
	if prompt := exportText(s.M["system_prompt"], ""); prompt != "" {
		system = htmlCollapsible("system-prompt", htmlIconShield, "System Prompt (Persona)",
			`<div class="content">`+exportEscape(prompt)+"</div>", 12, "system-prompt-section active")
	}
	msgs, _ := s.M["messages"].([]any)
	return fmt.Sprintf(`
        <div class="%s" id="view-%s">
            <header class="fade-in">
                <h1>%s</h1>
                <div class="meta">
                    <div class="meta-item"><strong>ID:</strong> %s</div>
                    <div class="meta-item"><strong>Model:</strong> %s</div>
                    <div class="meta-item"><strong>Started:</strong> %s</div>
                </div>
                %s
            </header>
            <main>
                %s
            </main>
        </div>
        `, class, exportEscape(exportText(s.M["id"], "N/A")), exportEscape(exportText(s.M["title"], "Hermes Session")),
		exportEscape(exportText(s.M["id"], "N/A")), exportEscape(exportText(s.M["model"], "Unknown")),
		htmlTimestamp(s.M["started_at"]), system, htmlMessages(msgs))
}

func htmlCollapsible(kind, icon, title, inner string, spaces int, outer string) string {
	if outer == "" {
		outer = kind
	}
	indent := "\n" + strings.Repeat(" ", spaces)
	return indent + strings.Join([]string{
		`<div class="` + outer + `">`,
		`    <div class="` + kind + `-header">`,
		"        " + htmlChevron,
		"        " + icon + " " + title,
		"    </div>",
		`    <div class="` + kind + `-content">`,
		"        " + inner,
		"    </div>",
		"</div>",
	}, indent) + indent
}

func htmlContent(content any) string {
	list, ok := content.([]any)
	if !ok {
		return exportText(content, "")
	}
	var parts []string
	for _, item := range list {
		part, ok := item.(*pyval.Map)
		if !ok {
			parts = append(parts, pyval.Str(item))
			continue
		}
		switch part.M["type"] {
		case "text":
			parts = append(parts, exportText(part.M["text"], ""))
		case "image_url":
			parts = append(parts, "[Image Attachment]")
		}
	}
	return strings.Join(parts, "\n")
}

func htmlMessages(messages []any) string {
	var out strings.Builder
	for i, raw := range messages {
		m, ok := raw.(*pyval.Map)
		if !ok {
			continue
		}
		role := exportText(m.M["role"], "unknown")
		if role == "session_meta" {
			continue
		}
		icon := htmlIconTerminal
		switch role {
		case "user":
			icon = htmlIconUser
		case "assistant":
			icon = htmlIconBot
		case "system":
			icon = htmlIconShield
		}
		class := strings.Map(func(r rune) rune {
			if r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) {
				return unicode.ToLower(r)
			}
			return '-'
		}, role)
		delay := ""
		if i < 10 {
			delay = ` style="animation-delay: ` + pyval.FloatRepr(float64(i)*0.05) + `s"`
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		fmt.Fprintf(&out, `<div class="message message-%s active"%s>  <div class="message-header">    <div class="role-badge">%s %s %s</div>    <div class="timestamp">%s</div>  </div>  <div class="message-body">`, class, delay, htmlChevron, icon, exportEscape(role), htmlTimestamp(m.M["timestamp"]))
		calls, _ := m.M["tool_calls"].([]any)
		for _, v := range calls {
			call, ok := v.(*pyval.Map)
			if !ok {
				continue
			}
			fn, _ := call.M["function"].(*pyval.Map)
			if fn == nil {
				fn = pyval.NewMap()
			}
			name, ok := fn.Get("name")
			if !ok {
				name = "unknown"
			}
			args, ok := fn.Get("arguments")
			if !ok {
				args = "{}"
			}
			out.WriteString(htmlCollapsible("tool-call", htmlIconWrench, "Tool Call: "+exportEscape(pyval.Str(name)),
				"<pre><code>"+exportEscape(pyval.Str(args))+"</code></pre>", 16, ""))
		}
		if text := exportEscape(htmlContent(m.M["content"])); text != "" {
			if role == "tool" {
				text = "<pre><code>" + text + "</code></pre>"
			}
			out.WriteString(`  <div class="content">` + text + "</div>")
		}
		if reasoning := exportText(m.M["reasoning"], exportText(m.M["reasoning_content"], "")); reasoning != "" {
			out.WriteString(htmlCollapsible("reasoning", htmlIconSparkles, "Reasoning", `<div class="content">`+exportEscape(reasoning)+"</div>", 12, ""))
		}
		out.WriteString("  </div></div>")
	}
	return out.String()
}
