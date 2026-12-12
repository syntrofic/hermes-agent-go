package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"time"

	"github.com/syntrofic/hermes-agent-go/internal/home"
)

type RoutingOrphan struct {
	ID, Source, Donor, Key, Evidence, Reason string
	Messages                                 int
	started                                  float64
	active                                   sql.NullFloat64
	user, parent, profile                    string
}

func (r RoutingOrphan) Adoptable() bool { return r.Donor != "" && r.Reason == "" }

func (db *DB) profileOwner() any {
	path, err := filepath.EvalSymlinks(db.Path)
	if err != nil {
		return nil
	}
	root, err := filepath.EvalSymlinks(home.DefaultRoot())
	if err != nil {
		return nil
	}
	dir := filepath.Dir(path)
	if dir == root {
		return "default"
	}
	if filepath.Dir(dir) == filepath.Join(root, "profiles") && home.ProfileIDRe.MatchString(filepath.Base(dir)) {
		return filepath.Base(dir)
	}
	return nil
}

func routingDonor(tx *sql.Tx, r *RoutingOrphan, gap float64, owner any) error {
	query := `SELECT s.id,s.session_key FROM sessions s WHERE s.session_key IS NOT NULL AND COALESCE(s.source,'')=? AND (? IS NULL OR COALESCE(s.profile_name,?)=?)`
	profile := r.profile
	if profile == "" && owner != nil {
		profile = owner.(string)
	}
	args := []any{r.Source, owner, owner, profile}
	if r.parent != "" {
		err := tx.QueryRow(query+" AND s.id=?", append(args, r.parent)...).Scan(&r.Donor, &r.Key)
		if err == sql.ErrNoRows {
			r.Reason = "parent session carries no gateway identity of this source"
			return nil
		}
		r.Evidence = "lineage"
		return err
	}
	query += ` AND s.id!=? AND (COALESCE(s.user_id,'')='' OR ?='' OR s.user_id=?) AND ` + lastActiveSQL + ` BETWEEN ? AND ? AND ` + lastActiveSQL + ` < ? ORDER BY ` + lastActiveSQL + ` DESC LIMIT 2`
	rows, err := tx.Query(query, append(args, r.ID, r.user, r.user, r.started-gap, r.started+gap, r.active)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		r.Reason = fmt.Sprintf("no keyed predecessor fell quiet within %.0fs of this session's start", gap)
		return rows.Err()
	}
	if err = rows.Scan(&r.Donor, &r.Key); err != nil {
		return err
	}
	if rows.Next() {
		r.Donor, r.Key = "", ""
		r.Reason = "ambiguous: more than one keyed predecessor matches this window"
	} else {
		r.Evidence = "contiguity"
	}
	return rows.Err()
}

func (db *DB) RoutingOrphans(gap float64) ([]RoutingOrphan, error) {
	tx, err := db.beginRead()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT s.id,COALESCE(s.source,''),COALESCE(s.user_id,''),COALESCE(s.started_at,0),
      COALESCE(s.parent_session_id,''),COALESCE(s.profile_name,''),` + lastActiveSQL + `,(SELECT COUNT(*) FROM messages m WHERE m.session_id=s.id)
      FROM sessions s WHERE s.session_key IS NULL AND EXISTS(SELECT 1 FROM messages m WHERE m.session_id=s.id)
      AND COALESCE(s.source,'')!='tool' AND ` + jsonExtract("s.model_config", "$._branched_from") + " IS NULL AND " + jsonExtract("s.model_config", "$._delegate_from") + " IS NULL ORDER BY s.started_at ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var records []RoutingOrphan
	for rows.Next() {
		var r RoutingOrphan
		if err = rows.Scan(&r.ID, &r.Source, &r.user, &r.started, &r.parent, &r.profile, &r.active, &r.Messages); err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	owner := db.profileOwner()
	claims := make(map[string]int)
	for i := range records {
		if err = routingDonor(tx, &records[i], gap, owner); err != nil {
			return nil, err
		}
		if records[i].Adoptable() {
			claims[records[i].Donor]++
		}
	}
	for i, r := range records {
		if claims[r.Donor] > 1 {
			records[i].Reason = "ambiguous: more than one unkeyed session claims this predecessor"
		}
	}
	return records, tx.Commit()
}

// AdoptRouting checks the donor, namespace and unkeyed recipient again under
// the write transaction. Never retire the donor if the claim fell through.
func (db *DB) AdoptRouting(r RoutingOrphan) (bool, error) {
	if !r.Adoptable() || r.ID == "" || r.Donor == r.ID || r.Key == "" {
		return false, nil
	}
	owner := db.profileOwner()
	changed := false
	err := db.withWrite(func(tx *sql.Tx) error {
		result, err := tx.Exec(`UPDATE sessions AS o SET
          session_key=d.session_key,chat_id=COALESCE(o.chat_id,d.chat_id),chat_type=COALESCE(o.chat_type,d.chat_type),
          thread_id=COALESCE(o.thread_id,d.thread_id),user_id=COALESCE(o.user_id,d.user_id),
          origin_json=COALESCE(o.origin_json,d.origin_json),display_name=COALESCE(o.display_name,d.display_name),
          parent_session_id=COALESCE(o.parent_session_id,d.id)
          FROM sessions AS d WHERE o.id=? AND d.id=? AND o.session_key IS NULL AND d.session_key=?
          AND COALESCE(o.source,'')=COALESCE(d.source,'') AND COALESCE(o.source,'')=?
          AND (? IS NULL OR COALESCE(NULLIF(o.profile_name,''),?)=COALESCE(NULLIF(d.profile_name,''),?))`,
			r.ID, r.Donor, r.Key, r.Source, owner, owner, owner)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return err
		}
		_, err = tx.Exec("UPDATE sessions SET ended_at=COALESCE(ended_at,?),end_reason='superseded_by_repair' WHERE id=?", float64(time.Now().UnixNano())/1e9, r.Donor)
		changed = err == nil
		return err
	})
	return changed && err == nil, err
}
