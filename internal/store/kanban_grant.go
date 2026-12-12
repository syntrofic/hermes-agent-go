package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
)

// KanbanGrant passes a live lease through a private pipe to the owner's child.
// It must never enter a policy, RPC response, command line or log.
type KanbanGrant struct {
	Session, Admission, Holder string
	Epoch, Generation, Last    int64
}

func (t *ResumeTurn) KanbanGrant(r GatewayAdmission) KanbanGrant {
	return KanbanGrant{t.id, r.ID, t.holder, r.Epoch, r.Generation, t.last}
}
func (db *DB) BorrowKanbanTurn(g KanbanGrant, request string) (*ResumeTurn, error) {
	denied := errors.New("invalid kanban turn grant")
	if !strings.HasPrefix(g.Holder, fmt.Sprintf("cli:pid=%d:", os.Getppid())) || !strings.HasPrefix(request, "kanban:") {
		return nil, denied
	}
	t := &ResumeTurn{db: db, id: g.Session, holder: g.Holder, last: g.Last}
	err := db.withWrite(func(tx *sql.Tx) error {
		t.key = turnLeaseKeyTx(tx, g.Session)
		var valid bool
		err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM sessions s JOIN session_admissions a ON a.target_session_id=s.id
    WHERE s.id=? AND s.source='kanban' AND s.runtime_generation=? AND a.admission_id=? AND a.generation=s.runtime_generation
    AND a.owner_epoch=? AND a.status='started' AND a.request_id=?)
    AND EXISTS (SELECT 1 FROM runtime_epoch WHERE singleton=1 AND epoch=?)
    AND EXISTS (SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND holder=? AND expires_at>unixepoch())
    AND (SELECT COALESCE(MAX(id),0) FROM messages WHERE session_id=?)=?`,
			g.Session, g.Generation, g.Admission, g.Epoch, request, g.Epoch, t.key, t.holder, g.Session, g.Last).Scan(&valid)
		if err != nil || !valid {
			return denied
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}
