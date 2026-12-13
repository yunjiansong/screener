package store

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"stockscreener/internal/screen"
)

const currentSchemaVersion = 3

type migration struct {
	version int
	apply   func(tx *sql.Tx) error
}

var schemaMigrations = []migration{
	{version: 1, apply: migrateV1},
	{version: 2, apply: migrateV2},
	{version: 3, apply: migrateV3},
}

func (s *Store) migrate() error {
	var ver int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	for _, m := range schemaMigrations {
		if ver >= m.version {
			continue
		}
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if err := m.apply(tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migrate v%d: %w", m.version, err)
		}
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.version)); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		ver = m.version
	}
	return nil
}

func columnExists(tx *sql.Tx, table, col string) (bool, error) {
	rows, err := tx.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == col {
			return true, nil
		}
	}
	return false, rows.Err()
}

func addColumnIfMissing(tx *sql.Tx, table, col, def string) error {
	exists, err := columnExists(tx, table, col)
	if err != nil || exists {
		return err
	}
	_, err = tx.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, col, def))
	return err
}

// migrateV1 brings pre-versioned databases up to the v1 baseline without swallowing errors.
func migrateV1(tx *sql.Tx) error {
	cols := []struct{ table, col, def string }{
		{"judgements", "worry", "TEXT NOT NULL DEFAULT ''"},
		{"judgements", "why", "TEXT NOT NULL DEFAULT ''"},
		{"judgements", "falsify", "TEXT NOT NULL DEFAULT ''"},
		{"judgements", "review_on", "TEXT NOT NULL DEFAULT ''"},
		{"judgements", "falsify_rules", "TEXT NOT NULL DEFAULT '[]'"},
		{"judgements", "snapshot_json", "TEXT NOT NULL DEFAULT '{}'"},
		{"skill_runs", "snapshot_id", "TEXT NOT NULL DEFAULT ''"},
		{"ai_diagnosis", "snapshot_id", "TEXT NOT NULL DEFAULT ''"},
		{"ai_diagnosis", "meta_json", "TEXT NOT NULL DEFAULT '{}'"},
	}
	for _, c := range cols {
		if err := addColumnIfMissing(tx, c.table, c.col, c.def); err != nil {
			return err
		}
	}
	for _, ddl := range []string{
		`CREATE TABLE IF NOT EXISTS value_params (cik INTEGER PRIMARY KEY, json TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS company_zh (cik INTEGER PRIMARY KEY, ticker TEXT NOT NULL, name_zh TEXT NOT NULL, source TEXT NOT NULL)`,
	} {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}
	return nil
}

// migrateV2 separates financial fact identity (filing_hash) from market state and creates
// company-centric fact/market tables, backfilling existing snapshots seamlessly.
func migrateV2(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "ai_diagnosis", "filing_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := addColumnIfMissing(tx, "skill_runs", "filing_hash", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	for _, ddl := range []string{
		companyTablesSchema,
		`DROP TRIGGER IF EXISTS snapshot_insert`,
		`DROP TRIGGER IF EXISTS snapshot_update`,
	} {
		if _, err := tx.Exec(ddl); err != nil {
			return err
		}
	}

	// Backfill filing_hash on existing ai_diagnosis / skill_runs from evaluation_snapshots.
	snapToFiling := map[string]string{}
	rows, err := tx.Query(`SELECT id, detail_json FROM evaluation_snapshots`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		var e screen.Evaluation
		if json.Unmarshal([]byte(raw), &e) == nil {
			if fh := e.Company.FilingHash(); fh != "" {
				snapToFiling[id] = fh
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for snapID, fh := range snapToFiling {
		if _, err := tx.Exec(`UPDATE ai_diagnosis SET filing_hash=? WHERE snapshot_id=? AND filing_hash=''`, fh, snapID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE skill_runs SET filing_hash=? WHERE snapshot_id=? AND filing_hash=''`, fh, snapID); err != nil {
			return err
		}
	}

	// Seed company_facts and company_market from the latest completed run when empty.
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM company_facts`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		var runID int64
		err := tx.QueryRow(`SELECT id FROM runs WHERE status='done' ORDER BY id DESC LIMIT 1`).Scan(&runID)
		if err == nil {
			if err := backfillCompaniesFromRun(tx, runID); err != nil {
				return err
			}
		}
	}
	return nil
}

func backfillCompaniesFromRun(tx *sql.Tx, runID int64) error {
	rows, err := tx.Query(`SELECT detail_json FROM evaluations WHERE run_id=?`, runID)
	if err != nil {
		return err
	}
	var evals []*screen.Evaluation
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return err
		}
		var e screen.Evaluation
		if json.Unmarshal(raw, &e) == nil && e.CIK != 0 {
			evals = append(evals, &e)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	ts := now()
	for _, e := range evals {
		if err := upsertCompanyTx(tx, e, "", ts); err != nil {
			return err
		}
	}
	return nil
}

// migrateV3 adds durable AI job and batch DAG tables.
func migrateV3(tx *sql.Tx) error {
	_, err := tx.Exec(aiJobsSchema)
	return err
}
