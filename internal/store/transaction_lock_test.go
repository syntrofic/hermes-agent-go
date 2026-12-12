package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Emulate the first SystemPrompt write racing an idempotent retry from a
// second connection. A competing writer must not invalidate the snapshot
// while the callback is determining which system prompt to use.
func TestWriteReservesBeforeSnapshot(t *testing.T) {
	for _, mode := range []string{"wal", "delete"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HERMES_HOME", dir)
			if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("database:\n  journal_mode: "+mode+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "store ?#.db")
			first, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Close()
			second, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer second.Close()
			if _, err := second.SQL.Exec("PRAGMA busy_timeout=0"); err != nil {
				t.Fatal(err)
			}
			err = first.withWrite(func(tx *sql.Tx) error {
				var n int
				if err := tx.QueryRow("SELECT count(*) FROM state_meta").Scan(&n); err != nil {
					return err
				}
				snapshot, err := second.beginRead()
				if err != nil {
					return err
				}
				if err := snapshot.QueryRow("SELECT count(*) FROM state_meta").Scan(&n); err != nil {
					snapshot.Rollback()
					return err
				}
				if err := snapshot.Commit(); err != nil {
					return err
				}
				if _, err := second.SQL.Exec("INSERT INTO state_meta(key,value) VALUES('racer','1')"); err == nil {
					return errors.New("second writer invalidated active transaction snapshot")
				}
				_, err = tx.Exec("INSERT INTO state_meta(key,value) VALUES('first','1')")
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := second.SQL.Exec("INSERT INTO state_meta(key,value) VALUES('racer','1')"); err != nil {
				t.Fatal(err)
			}
			ro, err := OpenReadOnly(path)
			if err != nil {
				t.Fatal(err)
			}
			defer ro.Close()
			var n int
			if err := ro.SQL.QueryRow("SELECT count(*) FROM state_meta WHERE key IN ('first','racer')").Scan(&n); err != nil || n != 2 {
				t.Fatalf("writes not published: n=%d err=%v", n, err)
			}
		})
	}
}
