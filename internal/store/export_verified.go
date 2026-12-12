package store

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
)

// MarkdownOptions applies to both Markdown and Quarto Markdown exports.
type MarkdownOptions struct {
	OutputDir, Format      string
	Logical, Redact, Force bool
}

// MarkdownExport keeps pre-redaction message digests private. The display
// rows are read a second time inside the deletion transaction and compared
// with the versions that produced this exact file.
type MarkdownExport struct {
	Path           string
	MessageCount   int
	id, renderedID string
	body           [sha256.Size]byte
	display        map[string][sha256.Size]byte
}

func (db *DB) markdownLineage(id string) ([]string, error) {
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var source, cfg, parent string
	err = tx.QueryRow(`SELECT source, COALESCE(model_config,''), COALESCE(parent_session_id,'') FROM sessions WHERE id=?`, id).Scan(&source, &cfg, &parent)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if explicitForkChild(source, cfg, parent, false) {
		return []string{id}, nil
	}

	// get_compression_lineage walks up from the requested segment, then
	// follows the earliest genuine continuation at each hop. A sibling
	// outside that chain is exported alone.
	root := turnLeaseKeyTx(tx, id)
	ids := []string{root}
	seen := map[string]bool{root: true}
	for {
		var next string
		err := tx.QueryRow(`SELECT child.id FROM sessions child
			JOIN sessions parent ON parent.id = child.parent_session_id
			WHERE parent.id=? AND parent.end_reason='compression'
			`+nonContinuationChildSQL("child.", "parent.id")+` ORDER BY child.started_at ASC LIMIT 1`, ids[len(ids)-1]).Scan(&next)
		if err == sql.ErrNoRows {
			break
		}
		if err != nil {
			return nil, err
		}
		if seen[next] {
			break
		}
		ids = append(ids, next)
		seen[next] = true
	}
	if !seen[id] {
		return []string{id}, nil
	}
	return ids, nil
}

func digestDisplay(rows any) [sha256.Size]byte {
	return sha256.Sum256([]byte(pyval.JSONDumps(rows)))
}

// ExportMarkdown writes one file and appends its manifest entry. Logical
// histories inherit the final segment's metadata and retain segment headings.
func (db *DB) ExportMarkdown(id string, opts MarkdownOptions) (*MarkdownExport, error) {
	ids := []string{id}
	if opts.Logical {
		var err error
		ids, err = db.markdownLineage(id)
		if err != nil {
			return nil, err
		}
	}
	result := &MarkdownExport{id: id, display: make(map[string][sha256.Size]byte)}
	var segments, lineage, messages []any
	var tip *pyval.Map
	for _, sid := range ids {
		s, err := db.ExportTranscript(sid, false)
		if err != nil {
			return nil, err
		}
		if s == nil {
			continue
		}
		segment := s.M["messages"].([]any)
		result.display[sid] = digestDisplay(segment)
		segments = append(segments, s)
		lineage = append(lineage, sid)
		messages = append(messages, segment...)
		tip = s
	}
	if _, ok := result.display[id]; !ok {
		return nil, nil
	}
	if opts.Logical {
		data := pyval.NewMap()
		for _, key := range tip.Keys {
			data.Set(key, tip.M[key])
		}
		data.Set("segments", segments)
		data.Set("lineage_session_ids", lineage)
		data.Set("message_count", int64(len(messages)))
		data.Set("messages", messages)
		tip = data
	}
	if opts.Redact {
		tip = redactExportValue(tip).(*pyval.Map)
	}
	result.MessageCount = len(messages)
	result.renderedID = sessionID(tip.M)
	text, err := RenderSessionMarkdown(tip.M, opts.Format, float64(time.Now().UnixNano())/1e9)
	if err != nil {
		return nil, err
	}
	result.body = sha256.Sum256([]byte(text))
	result.Path, err = writeMarkdownFile(tip.M, opts.OutputDir, opts.Format, text, opts.Force)
	if err != nil {
		return nil, err
	}
	err = AppendManifestEntry(opts.OutputDir, tip.M, result.Path, opts.Format, float64(time.Now().UnixNano())/1e9)
	if err != nil {
		return nil, err
	}
	return result, nil
}

var markdownSHA = regexp.MustCompile("- SHA256 of exported body: `([0-9a-f]{64})`")

// Verify checks the upstream SHA marker, message count, session ID and the
// exact bytes produced here. Replacing a file and recalculating its public
// SHA marker must not authorize deletion of the original conversation.
func (e *MarkdownExport) Verify() string {
	data, err := os.ReadFile(e.Path)
	if err != nil {
		return "file missing"
	}
	text := strings.TrimPrefix(string(data), "\ufeff")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	match := markdownSHA.FindStringSubmatch(text)
	if match == nil {
		return "sha256 marker missing"
	}
	body := markdownSHA.ReplaceAllString(text, "- SHA256 of exported body: `pending`")
	if fmt.Sprintf("%x", sha256.Sum256([]byte(body))) != match[1] {
		return "sha256 mismatch"
	}
	if !strings.Contains(text, fmt.Sprintf("- Exported messages: `%d`", e.MessageCount)) {
		return "message count mismatch"
	}
	if !strings.Contains(text, "- Session id: `"+e.renderedID+"`") {
		return "session id mismatch"
	}
	if sha256.Sum256(data) != e.body {
		return "sha256 mismatch"
	}
	return ""
}

// ExportDeleteTargets names exactly the rows the ordinary delete will remove,
// including local lineage rows and recursive delegate children.
func (db *DB) ExportDeleteTargets(id string) ([]string, error) {
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	scope := ownedLineageIDsTx(tx, id)
	delegates, err := collectDelegateChildIDsTx(tx, scope)
	if err != nil {
		return nil, err
	}
	return orderedDeleteTargets(scope, delegates), nil
}

func orderedDeleteTargets(scope, delegates []string) []string {
	ids := slices.Concat(scope, delegates)
	slices.Sort(ids[1:len(scope)])
	slices.Sort(ids[len(scope):])
	return ids
}

func checkDisplaySnapshots(tx *sql.Tx, ids []string, exports []*MarkdownExport) (bool, error) {
	if len(ids) != len(exports) {
		return false, nil
	}
	for i, e := range exports {
		if e.id != ids[i] {
			return false, nil
		}
		for sid, want := range e.display {
			rows, err := exportMessages(tx, sid, true)
			if err != nil {
				return false, err
			}
			if digestDisplay(rows) != want {
				return false, nil
			}
		}
	}
	return true, nil
}

// DeleteVerifiedExports is the only path from export to deletion. It refuses
// missing or altered artifacts before acquiring the normal write guards.
func (db *DB) DeleteVerifiedExports(id string, exports []*MarkdownExport) ([]string, error) {
	if len(exports) == 0 {
		return nil, nil
	}
	for _, e := range exports {
		if e == nil || len(e.display) == 0 {
			return nil, nil
		}
		if why := e.Verify(); why != "" {
			return nil, fmt.Errorf("Export verification failed; not deleting session '%s': %s", e.renderedID, why)
		}
	}
	return db.deleteSession(id, exports)
}
