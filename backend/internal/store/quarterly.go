package store

import (
	"encoding/json"
	"stockscreener/internal/model"

	"stockscreener/internal/screen"
)

// Foreign filers whose latest quarters someone pulled from Yahoo on the detail page. Every
// later screen fetches their quarterly figures too, even when they fail L1.
const quarterlySchema = `
CREATE TABLE IF NOT EXISTS six_k_overrides(ticker TEXT NOT NULL,quarter_end_date TEXT NOT NULL,record TEXT NOT NULL,PRIMARY KEY(ticker,quarter_end_date));
CREATE TABLE IF NOT EXISTS quarterly_refresh (
	cik INTEGER PRIMARY KEY,
	ticker TEXT NOT NULL,
	at TEXT NOT NULL
);`

func (s *Store) MarkQuarterly(cik int, ticker string) error {
	_, err := s.db.Exec(`INSERT INTO quarterly_refresh(cik,ticker,at) VALUES(?,?,?)
		ON CONFLICT(cik) DO UPDATE SET ticker=excluded.ticker, at=excluded.at`, cik, ticker, now())
	return err
}

func (s *Store) QuarterlyCIKs() (map[int]bool, error) {
	rows, err := s.db.Query(`SELECT cik FROM quarterly_refresh`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var cik int
		if err := rows.Scan(&cik); err != nil {
			return nil, err
		}
		out[cik] = true
	}
	return out, rows.Err()
}

// ReplaceEvaluation overwrites one company's evaluation within a run and synchronizes
// the company-centric fact/market tables and snapshot archive.
func (s *Store) ReplaceEvaluation(runID int64, e *screen.Evaluation) error {
	return s.ReplaceEvaluationWithSource(runID, e, "")
}

// ReplaceEvaluationWithSource is ReplaceEvaluation recording the market data source.
func (s *Store) ReplaceEvaluationWithSource(runID int64, e *screen.Evaluation, marketSource string) error {
	if err := e.Seal(); err != nil {
		return err
	}
	sum, _ := json.Marshal(Summarize(e))
	det, _ := json.Marshal(e)
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A full screen stores the first version only in evaluations. Archive it
	// before the first single-company refresh replaces that row.
	if _, err := tx.Exec(`INSERT OR IGNORE INTO evaluation_snapshots(id, detail_json)
		SELECT json_extract(detail_json,'$.snapshotId'), detail_json FROM evaluations
		WHERE run_id=? AND cik=? AND json_extract(detail_json,'$.snapshotId')!=''`, runID, e.CIK); err != nil {
		return err
	}
	for _, y := range e.TTM {
		for _, o := range y.Overrides {
			body, err := json.Marshal(o)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(`INSERT INTO six_k_overrides(ticker,quarter_end_date,record) VALUES(?,?,?) ON CONFLICT(ticker,quarter_end_date) DO UPDATE SET record=excluded.record`, e.Ticker, o.End, string(body)); err != nil {
				return err
			}
		}
	}
	r, err := tx.Exec(`UPDATE evaluations SET stage=?, score=?, summary_json=?, detail_json=? WHERE run_id=? AND cik=?`,
		e.Stage, e.Score, string(sum), string(det), runID, e.CIK)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if err := upsertCompanyTx(tx, e, marketSource, now()); err != nil {
		return err
	}
	if e.SnapshotID != "" {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO evaluation_snapshots(id, detail_json) VALUES(?,?)`, e.SnapshotID, string(det)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) SixKOverrides() (map[string][]model.QuarterOverride, error) {
	rows, err := s.db.Query("SELECT ticker,record FROM six_k_overrides ORDER BY ticker,quarter_end_date")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]model.QuarterOverride{}
	for rows.Next() {
		var ticker, raw string
		if err := rows.Scan(&ticker, &raw); err != nil {
			return nil, err
		}
		var o model.QuarterOverride
		if err := json.Unmarshal([]byte(raw), &o); err != nil {
			return nil, err
		}
		out[ticker] = append(out[ticker], o)
	}
	return out, rows.Err()
}
