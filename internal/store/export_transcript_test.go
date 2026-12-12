package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/pyval"
	"github.com/syntrofic/hermes-agent-go/internal/redact"
)

// Golden data is recorded with testdata/store/record_session_exports.py.
func TestSessionTranscriptRenderersMatchOfficial(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/golden/sessions_transcripts.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := pyval.FromJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	golden := doc.(*pyval.Map).M
	s := golden["sample"].(*pyval.Map)
	sessions := []*pyval.Map{s}
	if md, err := RenderSessionMarkdown(s.M, "qmd", 1767323045.678); err != nil || md != golden["sample_qmd"] {
		t.Errorf("QMD: %v\ngot %s\nwant %s", err, md, golden["sample_qmd"])
	}
	now := time.Date(2026, 1, 2, 3, 4, 5, 678000000, time.UTC)
	prev := time.Local
	time.Local = time.UTC
	defer func() { time.Local = prev }()
	empty := pyval.NewMap()
	empty.Set("id", "empty")
	html := renderHTMLDocument([]*pyval.Map{s, empty}, now, "TESTONLY-NONCE")
	if digest := fmt.Sprintf("%x", sha256.Sum256([]byte(html))); digest != golden["sample_html"] {
		t.Errorf("HTML sha256=%s, want %s", digest, golden["sample_html"])
	}
	if strings.Contains(html, `foo" <script>`) || strings.Contains(html, `tool<'arg'>`) || !strings.Contains(html, "Tool Call: tool&lt;&#39;arg&#39;&gt;") {
		t.Error("unescaped message metadata")
	}
	for _, f := range []struct{ format, golden string }{{"md", "sample_md"}, {"jsonl", "sample_prompts"}} {
		if text, n := RenderUserPrompts(sessions, f.format); text != golden[f.golden] || n != 1 {
			t.Errorf("%s count=%d got=%s want=%s", f.format, n, text, golden[f.golden])
		}
	}
	var seq int
	encoder := traceEncoder{now: now, cwd: "/TESTONLY", redact: redact.Force, newID: func() string {
		seq++
		return fmt.Sprintf("00000000-0000-0000-0000-%012x", seq)
	}}
	var messages []*pyval.Map
	for _, m := range s.M["messages"].([]any) {
		messages = append(messages, m.(*pyval.Map))
	}
	trace, err := encoder.encode(messages, s.M["id"].(string), s.M["model"].(string))
	if err != nil || trace != golden["sample_trace"] {
		t.Errorf("trace: %v\ngot %s\nwant %s", err, trace, golden["sample_trace"])
	}
	encoder.redact = func(string) string { panic("redaction unavailable") }
	if result, err := encoder.encode(messages, "session", ""); result != "" || !errors.Is(err, ErrTraceRedaction) {
		t.Errorf("redactor failure returned %q, %v", result, err)
	}
}

func TestTraceAndHTMLReadDifferentTranscriptViews(t *testing.T) {
	db, err := Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.SQL.Exec(`INSERT INTO system_prompts(hash,prompt) VALUES('hash','system <prompt>');
	INSERT INTO sessions(id,source,started_at,model,system_prompt_hash,title) VALUES('sid','cli',10,'test-model','hash','DB_PASSWORD=TESTONLY-example-credential');
	INSERT INTO messages(session_id,role,content,timestamp,active,compacted,tool_calls,display_metadata) VALUES
	('sid','user','old message',11,0,1,NULL,NULL),
	('sid','user','deleted message',12,0,0,NULL,NULL),
	('sid','system','persona',13,1,0,NULL,NULL),
	('sid','user','Review the conversation above and update the skill library',14,1,0,NULL,NULL),
	('sid','assistant','curator reply',15,1,0,NULL,NULL),
	('sid','user','  <memory-context>private</memory-context>visible  ',16,1,0,NULL,NULL),
	('sid','assistant','[memory]',17,1,0,'[{"id":"call","function":{"name":"memory","arguments":"{}"}}]',NULL),
	('sid','tool','result',18,1,0,NULL,NULL),
	('sid','user','model only',19,1,0,NULL,'{"model_only":true}'),
	('sid','assistant','corrupt clock','<bad clock>',1,0,NULL,NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.ExportTranscript("sid", true)
	if err != nil {
		t.Fatal(err)
	}
	html := RenderSessionHTML([]*pyval.Map{s})
	for _, want := range []string{"system &lt;prompt&gt;", "old message", "Tool Call: memory", "corrupt clock", `<div class="timestamp">N/A</div>`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing HTML %q", want)
		}
	}
	for _, bad := range []string{"deleted message", "model only", "TESTONLY-example-credential", "<bad clock>"} {
		if strings.Contains(html, bad) {
			t.Errorf("unexpected HTML %q", bad)
		}
	}
	messages, model, err := db.TraceConversation("sid")
	if err != nil || len(messages) != 6 || model != "test-model" {
		t.Fatalf("replay rows=%d model=%s err=%v", len(messages), model, err)
	}
	body, err := BuildTraceJSONL(messages, "sid", model, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"content": "visible"`, `"name": "memory"`, "model only", `"type": "tool_result"`} {
		if !strings.Contains(body, want) {
			t.Errorf("trace missing %q", want)
		}
	}
	for _, bad := range []string{"old message", "deleted message", "curator reply", "[memory]", "<memory-context>", "persona"} {
		if strings.Contains(body, bad) {
			t.Errorf("unexpected trace %q", bad)
		}
	}
}

func TestTraceMostRecentConversation(t *testing.T) {
	db, err := Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if id, err := db.MostRecentTraceSession(); err != nil || id != "" {
		t.Fatalf("empty %q %v", id, err)
	}
	_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,parent_session_id,end_reason,model_config) VALUES
		('root','cli',10,NULL,'compression',NULL),
		('other','cli',20,NULL,NULL,NULL),
		('tip','cli',30,'root',NULL,NULL),
		('task','tool',40,'root',NULL,NULL),
		('worker','cli',50,'root',NULL,'{"_delegate_from":"root"}');
		INSERT INTO sessions(id,source,started_at,hidden,archived) VALUES
		('hidden','cli',70,1,0),('archived','cli',80,0,1);`)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := db.MostRecentTraceSession(); err != nil || id != "tip" {
		t.Fatalf("compression %q %v", id, err)
	}
	_, err = db.SQL.Exec(`INSERT INTO sessions(id,source,started_at,parent_session_id,end_reason,model_config) VALUES
		('before-reset','local',100,NULL,'session_reset',NULL),
		('after-reset','local',90,'before-reset',NULL,'{"_reset_from":"before-reset"}');
		INSERT INTO state_meta(key,value) VALUES
		('gateway.local_policy.v1:before-reset','{"session_id":"before-reset","lineage":["before-reset","after-reset"]}'),
		('gateway.local_policy.v1:broken','not-json');`)
	if err != nil {
		t.Fatal(err)
	}
	if id, err := db.MostRecentTraceSession(); err != nil || id != "after-reset" {
		t.Fatalf("reset %q %v", id, err)
	}
}
