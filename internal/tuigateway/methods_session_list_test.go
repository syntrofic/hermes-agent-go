package tuigateway

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/syntrofic/hermes-agent-go/internal/store"
)

func TestOracleTUISessionList(t *testing.T) {
	replayOracleTUISuite(t, "tui_session_list", func(t *testing.T, env oracleTUIEnv) {
		resetLiveSessions()
		if _, err := os.Stat(filepath.Join(env.HermesHome, "seed-sessions")); err != nil {
			return
		}
		db, err := store.Open(store.DefaultPath(env.HermesHome))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		// Idempotent seed (setup may have already inserted).
		_, _ = db.SQL.Exec(`DELETE FROM sessions WHERE id IN ('sess_alpha','sess_hidden','sess_kanban')`)
		for _, q := range []string{
			`INSERT INTO sessions (id, source, title, started_at, message_count, last_activity_at, hidden, archived) VALUES ('sess_alpha','cli','Alpha chat',1700000000.0,2,1700000100.0,0,0)`,
			`INSERT INTO sessions (id, source, title, started_at, message_count, last_activity_at, hidden, archived) VALUES ('sess_hidden','cli','Hidden',1700000200.0,1,1700000300.0,1,0)`,
			`INSERT INTO sessions (id, source, title, started_at, message_count, last_activity_at, hidden, archived) VALUES ('sess_kanban','kanban','Worker',1700000400.0,0,1700000500.0,0,0)`,
		} {
			if _, err := db.SQL.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
	})
}
