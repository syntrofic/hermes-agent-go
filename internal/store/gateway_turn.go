package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
)

// GatewayMedia records retry evidence only. The provider receives the
// bytes captured in memory, never a path reopened from a prior admission.
type GatewayMedia struct {
	Name   string `json:"name"`
	MIME   string `json:"mime"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}
type admissionPayload struct {
	Text   string         `json:"text"`
	Images []GatewayMedia `json:"attachments_v1,omitempty"`
}

// GatewayAdmission is the durable identity of one prompt. Request IDs are
// scoped to the submitting principal and conversation, across reconnects.
type GatewayAdmission struct {
	Images                                 []GatewayMedia `json:"-"`
	ID, SessionID, Status, Outcome, Digest string
	Sequence, Epoch, Generation            int64
}

func readAdmission(row *sql.Row) (GatewayAdmission, error) {
	var r GatewayAdmission
	err := row.Scan(&r.ID, &r.SessionID, &r.Status, &r.Outcome, &r.Sequence, &r.Epoch, &r.Generation, &r.Digest)
	return r, err
}

const receiptQuery = `SELECT admission_id,target_session_id,status,coalesce(outcome,''),seq,coalesce(owner_epoch,0),coalesce(generation,0),payload_digest
FROM session_admissions WHERE target_session_id=? AND principal_id=? AND `

func (db *DB) GatewayReceipt(session, principal, id string) (GatewayAdmission, error) {
	return readAdmission(db.SQL.QueryRow(receiptQuery+"admission_id=?", session, principal, id))
}

func (db *DB) GatewayRetry(session, principal, request string) (GatewayAdmission, error) {
	row, err := readAdmission(db.SQL.QueryRow(receiptQuery+"request_id=?", session, principal, request))
	if err != nil {
		return row, err
	}
	var raw string
	err = db.SQL.QueryRow("SELECT payload_json FROM session_admissions WHERE admission_id=? AND target_session_id=? AND principal_id=?", row.ID, session, principal).Scan(&raw)
	if err != nil {
		return row, err
	}
	var payload admissionPayload
	if err = json.Unmarshal([]byte(raw), &payload); err != nil {
		return row, err
	}
	row.Images = payload.Images
	return row, nil
}

// The lease excludes CLI resumes and all other owners. Check the epoch and
// advance the generation in the same transaction as recording the admission.
func (r *ResumeTurn) Admit(principal, request, digest, text string, epoch int64, images ...GatewayMedia) (GatewayAdmission, error) {
	admission := GatewayAdmission{Images: images, ID: uuid.NewString(), SessionID: r.id, Status: "started", Epoch: epoch, Digest: digest}
	payload, _ := json.Marshal(admissionPayload{Text: text, Images: images})
	lineage, _ := json.Marshal([]string{r.id})
	err := r.db.withWrite(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE sessions SET runtime_generation=runtime_generation+1, runtime_revision=runtime_revision+1
          WHERE id=? AND EXISTS (SELECT 1 FROM runtime_epoch WHERE singleton=1 AND epoch=?)
          AND EXISTS (SELECT 1 FROM session_turn_leases WHERE conversation_id=? AND holder=? AND expires_at>unixepoch())
          RETURNING runtime_generation`, r.id, epoch, r.key, r.holder).Scan(&admission.Generation)
		if err != nil {
			return fmt.Errorf("admission fence: %w", err)
		}
		return tx.QueryRow(`INSERT INTO session_admissions(admission_id,request_id,principal_id,target_session_id,
            lineage_json,payload_json,payload_digest,intent,status,owner_epoch,generation)
            VALUES(?,?,?,?,?,?,?,'queue','started',?,?) RETURNING seq`, admission.ID, request, principal,
			r.id, string(lineage), string(payload), digest, epoch, admission.Generation).Scan(&admission.Sequence)
	})
	return admission, err
}

func (r *ResumeTurn) FinishAdmission(a GatewayAdmission, outcome string) error {
	return r.db.withWrite(func(tx *sql.Tx) error {
		result, err := tx.Exec(`UPDATE session_admissions SET status='terminal',outcome=?
              WHERE admission_id=? AND target_session_id=? AND owner_epoch=? AND generation=? AND status='started'
              AND EXISTS(SELECT 1 FROM runtime_epoch WHERE singleton=1 AND epoch=?)`, outcome, a.ID, r.id, a.Epoch, a.Generation, a.Epoch)
		if err != nil {
			return err
		}
		if count, e := result.RowsAffected(); e != nil || count != 1 {
			return errors.New("admission ownership changed")
		}
		_, err = tx.Exec("UPDATE sessions SET runtime_revision=runtime_revision+1 WHERE id=?", r.id)
		return err
	})
}
