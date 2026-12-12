package projects

import (
	"database/sql"
	"path/filepath"
	"time"
)

const discoveryKey = "repo_discovery_policy"

type Repo struct {
	Root     string `json:"root"`
	Label    string `json:"label"`
	LastSeen int64  `json:"last_seen"`
}

func setDiscoveryKey(tx *sql.Tx, key *string) error {
	if key == nil {
		return nil
	}
	_, err := tx.Exec("INSERT INTO project_meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", discoveryKey, *key)
	return err
}

// ReconcilePolicy clears results produced by a different set of scan roots.
// Rows from releases without policy tracking are valid only for the default.
func (s *Store) ReconcilePolicy(key string, preserveLegacy bool) (bool, error) {
	clear := false
	err := s.write(func(tx *sql.Tx) error {
		var previous string
		err := tx.QueryRow("SELECT value FROM project_meta WHERE key=?", discoveryKey).Scan(&previous)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil && previous == key {
			return nil
		}
		clear = err == nil || !preserveLegacy
		if clear {
			if _, err = tx.Exec("DELETE FROM discovered_repos"); err != nil {
				return err
			}
		}
		return setDiscoveryKey(tx, &key)
	})
	return clear && err == nil, err
}

// RecordRepos atomically replaces an authoritative scan or merges a partial
// scan. An empty authoritative scan clears stale rows.
func (s *Store) RecordRepos(repos []Repo, replace bool, key *string) (int, error) {
	now := time.Now().Unix()
	err := s.write(func(tx *sql.Tx) error {
		if replace {
			if _, err := tx.Exec("DELETE FROM discovered_repos"); err != nil {
				return err
			}
		}
		for _, entry := range repos {
			norm, err := normalizePath(entry.Root)
			if err != nil {
				return err
			}
			label := entry.Label
			if label == "" {
				label = filepath.Base(norm)
			}
			if _, err = tx.Exec("INSERT INTO discovered_repos(root,label,last_seen) VALUES(?,?,?) ON CONFLICT(root) DO UPDATE SET label=excluded.label,last_seen=excluded.last_seen", norm, label, now); err != nil {
				return err
			}
		}
		return setDiscoveryKey(tx, key)
	})
	if err != nil {
		return 0, err
	}
	return len(repos), nil
}

func (s *Store) DiscoveredRepos() ([]Repo, error) {
	rows, err := s.Query("SELECT root,label,last_seen FROM discovered_repos ORDER BY last_seen DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	repos := []Repo{}
	for rows.Next() {
		var item Repo
		var label sql.NullString
		if err = rows.Scan(&item.Root, &label, &item.LastSeen); err != nil {
			return nil, err
		}
		item.Label = label.String
		repos = append(repos, item)
	}
	return repos, rows.Err()
}
