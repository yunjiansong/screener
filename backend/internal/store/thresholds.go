package store

import (
	"database/sql"
	"encoding/json"

	"stockscreener/internal/config"
)

// ThresholdsSchema is idempotent for both existing and new databases.
const ThresholdsSchema = `
CREATE TABLE IF NOT EXISTS screen_thresholds (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	version INTEGER NOT NULL CHECK (version > 0),
	values_json TEXT NOT NULL
);`

// ScreenConfig leaves deployment settings and non-editable lists in the base
// config. Until the first save the caller's file/defaults are revision zero.
func (s *Store) ScreenConfig(base config.Config) (config.Config, int64, error) {
	var version int64
	var raw []byte
	err := s.db.QueryRow(`SELECT version,values_json FROM screen_thresholds WHERE id=1`).Scan(&version, &raw)
	if err == sql.ErrNoRows {
		return base, 0, nil
	}
	if err != nil {
		return base, 0, err
	}
	var v config.Thresholds
	if err := json.Unmarshal(raw, &v); err != nil {
		return base, 0, err
	}
	if err := v.Validate(); err != nil {
		return base, 0, err
	}
	return base.WithThresholds(v), version, nil
}

// SetThresholds uses one conditional write, including for competing first saves.
// A stale revision never overwrites another administrator's changes.
func (s *Store) SetThresholds(v config.Thresholds, expectedVersion int64) (bool, error) {
	if err := v.Validate(); err != nil {
		return false, err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	var res sql.Result
	if expectedVersion == 0 {
		res, err = s.db.Exec(`INSERT INTO screen_thresholds(id,version,values_json)
			VALUES(1,1,?) ON CONFLICT(id) DO NOTHING`, string(raw))
	} else {
		res, err = s.db.Exec(`UPDATE screen_thresholds SET version=version+1, values_json=?
			WHERE id=1 AND version=?`, string(raw), expectedVersion)
	}
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// RunThresholds returns only the screening rules, never the full run config.
// Older runs used a fixed 10x stress multiple and have no troughMultiple key.
func (s *Store) RunThresholds(id int64) (*config.Thresholds, error) {
	var raw []byte
	err := s.db.QueryRow(`SELECT config_json FROM runs WHERE id=?
		AND json_type(config_json,'$.dislocation.maxDrawdown') IN ('real','integer')`, id).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v := config.Default().Thresholds()
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return &v, nil
}
