package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const aiJobsSchema = `
CREATE TABLE IF NOT EXISTS ai_batches (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	started_at TEXT NOT NULL,
	finished_at TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,            -- running | cancelling | done | cancelled
	engines_json TEXT NOT NULL,
	xpulse INTEGER NOT NULL DEFAULT 0,
	rollup INTEGER NOT NULL DEFAULT 0,
	targets_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS ai_jobs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	batch_id INTEGER NOT NULL DEFAULT 0,
	cik INTEGER NOT NULL,
	ticker TEXT NOT NULL,
	kind TEXT NOT NULL,              -- diagnosis | moat | rollup | xpulse | skill
	skill_id INTEGER NOT NULL DEFAULT 0,
	trigger TEXT NOT NULL,           -- manual | schedule | alert:... | auto | batch
	engine TEXT NOT NULL,            -- codex | claude | agy | grok
	auto INTEGER NOT NULL DEFAULT 0,
	depends_on_json TEXT NOT NULL DEFAULT '[]',
	status TEXT NOT NULL,            -- queued | running | done | failed | cancelled
	error TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT NOT NULL DEFAULT '',
	finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ai_jobs_status ON ai_jobs(status, engine, id);
CREATE INDEX IF NOT EXISTS ai_jobs_cik ON ai_jobs(cik, status);
CREATE INDEX IF NOT EXISTS ai_jobs_batch ON ai_jobs(batch_id, id);`

type AIJob struct {
	ID         int64   `json:"id"`
	BatchID    int64   `json:"batchId,omitempty"`
	CIK        int     `json:"cik"`
	Ticker     string  `json:"ticker"`
	Kind       string  `json:"kind"`
	SkillID    int64   `json:"skillId,omitempty"`
	Trigger    string  `json:"trigger"`
	Engine     string  `json:"engine"`
	Auto       bool    `json:"auto,omitempty"`
	DependsOn  []int64 `json:"dependsOn,omitempty"`
	Status     string  `json:"status"`
	Error      string  `json:"error,omitempty"`
	CreatedAt  string  `json:"createdAt"`
	StartedAt  string  `json:"startedAt,omitempty"`
	FinishedAt string  `json:"finishedAt,omitempty"`
}

type BatchTarget struct {
	CIK    int    `json:"cik"`
	Ticker string `json:"ticker"`
}

type BatchCompany struct {
	CIK    int      `json:"cik"`
	Ticker string   `json:"ticker"`
	Step   string   `json:"step"` // waiting | xpulse | diagnosis | rollup | done | cancelled
	Errors []string `json:"errors,omitempty"`
}

type BatchStatus struct {
	ID        int64          `json:"id,omitempty"`
	Status    string         `json:"status,omitempty"` // running | cancelling | done | cancelled
	Started   string         `json:"started"`
	Finished  string         `json:"finished,omitempty"`
	Engines   []string       `json:"engines"`
	XPulse    bool           `json:"xpulse"`
	Rollup    bool           `json:"rollup"`
	Companies []BatchCompany `json:"companies"`
}

// RecoverRunningAIJobs resets jobs left in 'running' after an unclean shutdown and
// finalizes any cancelling batches whose jobs have all terminated.
func (s *Store) RecoverRunningAIJobs() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE ai_jobs SET status='queued', started_at='' WHERE status='running'`); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE ai_batches SET status='cancelled', finished_at=?
		WHERE status='cancelling' AND finished_at=''
		AND NOT EXISTS (SELECT 1 FROM ai_jobs j WHERE j.batch_id=ai_batches.id AND j.status IN ('queued','running'))`, now()); err != nil {
		return err
	}
	return tx.Commit()
}

// EnqueueAIJob inserts a standalone job unless the same company/kind/skill/engine is
// already queued or running.
func (s *Store) EnqueueAIJob(j AIJob) (int64, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var dup int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM ai_jobs WHERE cik=? AND kind=? AND skill_id=? AND engine=? AND status IN ('queued','running')`,
		j.CIK, j.Kind, j.SkillID, j.Engine).Scan(&dup); err != nil {
		return 0, false, err
	}
	if dup > 0 {
		return 0, false, nil
	}
	id, err := insertAIJobTx(tx, j, now())
	if err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, err
	}
	return id, true, nil
}

func insertAIJobTx(tx *sql.Tx, j AIJob, createdAt string) (int64, error) {
	deps := "[]"
	if len(j.DependsOn) > 0 {
		b, err := json.Marshal(j.DependsOn)
		if err != nil {
			return 0, err
		}
		deps = string(b)
	}
	auto := 0
	if j.Auto {
		auto = 1
	}
	res, err := tx.Exec(`INSERT INTO ai_jobs(batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,'queued',?)`,
		j.BatchID, j.CIK, strings.ToUpper(j.Ticker), j.Kind, j.SkillID, j.Trigger, j.Engine, auto, deps, createdAt)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ClaimNextAIJob atomically claims the oldest queued job for engine whose dependencies have
// all reached a terminal state (done, failed, or cancelled).
func (s *Store) ClaimNextAIJob(engine string) (*AIJob, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT id,batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,error,created_at
		FROM ai_jobs WHERE engine=? AND status='queued' ORDER BY id ASC`, engine)
	if err != nil {
		return nil, err
	}
	var candidates []AIJob
	for rows.Next() {
		j, err := scanAIJob(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		candidates = append(candidates, j)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	var picked *AIJob
	for i := range candidates {
		ok, err := depsTerminalTx(tx, candidates[i].DependsOn)
		if err != nil {
			return nil, err
		}
		if ok {
			picked = &candidates[i]
			break
		}
	}
	if picked == nil {
		return nil, nil
	}
	ts := now()
	if _, err := tx.Exec(`UPDATE ai_jobs SET status='running', started_at=? WHERE id=?`, ts, picked.ID); err != nil {
		return nil, err
	}
	picked.Status = "running"
	picked.StartedAt = ts
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return picked, nil
}

func depsTerminalTx(tx *sql.Tx, deps []int64) (bool, error) {
	if len(deps) == 0 {
		return true, nil
	}
	for _, id := range deps {
		var status string
		err := tx.QueryRow(`SELECT status FROM ai_jobs WHERE id=?`, id).Scan(&status)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return false, err
		}
		if status != "done" && status != "failed" && status != "cancelled" {
			return false, nil
		}
	}
	return true, nil
}

// FinishAIJob marks job id as done or failed (preserving an existing cancelled status)
// and finalizes its parent batch when all jobs in that batch have terminated.
func (s *Store) FinishAIJob(id int64, jobErr error) (*AIJob, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRow(`SELECT id,batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,error,created_at,started_at,finished_at
		FROM ai_jobs WHERE id=?`, id)
	j, err := scanSingleAIJob(row)
	if err != nil {
		return nil, err
	}
	ts := now()
	if j.Status != "cancelled" || j.FinishedAt == "" {
		status := "done"
		errMsg := ""
		if jobErr != nil {
			status = "failed"
			errMsg = jobErr.Error()
		}
		if _, err := tx.Exec(`UPDATE ai_jobs SET status=?, error=?, finished_at=? WHERE id=?`, status, errMsg, ts, id); err != nil {
			return nil, err
		}
		j.Status, j.Error, j.FinishedAt = status, errMsg, ts
	}
	if j.BatchID > 0 {
		var remaining int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM ai_jobs WHERE batch_id=? AND status IN ('queued','running')`, j.BatchID).Scan(&remaining); err != nil {
			return nil, err
		}
		if remaining == 0 {
			if _, err := tx.Exec(`UPDATE ai_batches SET finished_at=?, status=CASE WHEN status='cancelling' THEN 'cancelled' ELSE 'done' END
				WHERE id=? AND finished_at=''`, ts, j.BatchID); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &j, nil
}

// CreateAIBatch creates a persistent batch and its per-company DAG of jobs:
// optional xpulse -> parallel per-engine diagnoses -> optional rollup.
func (s *Store) CreateAIBatch(targets []BatchTarget, engines []string, xpulse, rollup bool, autoEngine string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var active int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM ai_batches WHERE finished_at=''`).Scan(&active); err != nil {
		return 0, err
	}
	if active > 0 {
		return 0, fmt.Errorf("已有批量诊断在运行")
	}

	engJSON, _ := json.Marshal(engines)
	targJSON, _ := json.Marshal(targets)
	xpFlag, roFlag := 0, 0
	if xpulse {
		xpFlag = 1
	}
	if rollup {
		roFlag = 1
	}
	ts := now()
	res, err := tx.Exec(`INSERT INTO ai_batches(started_at,status,engines_json,xpulse,rollup,targets_json) VALUES(?,'running',?,?,?,?)`,
		ts, string(engJSON), xpFlag, roFlag, string(targJSON))
	if err != nil {
		return 0, err
	}
	batchID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}

	for _, t := range targets {
		var xpulseID int64
		if xpulse {
			xpulseID, err = insertAIJobTx(tx, AIJob{
				BatchID: batchID, CIK: t.CIK, Ticker: t.Ticker,
				Kind: "xpulse", Trigger: "batch", Engine: "grok",
			}, ts)
			if err != nil {
				return 0, err
			}
		}
		var diagDeps []int64
		if xpulseID > 0 {
			diagDeps = []int64{xpulseID}
		}
		diagIDs := make([]int64, 0, len(engines))
		for _, eng := range engines {
			id, err := insertAIJobTx(tx, AIJob{
				BatchID: batchID, CIK: t.CIK, Ticker: t.Ticker,
				Kind: "diagnosis", Trigger: "batch", Engine: eng, DependsOn: diagDeps,
			}, ts)
			if err != nil {
				return 0, err
			}
			diagIDs = append(diagIDs, id)
		}
		if rollup {
			if _, err := insertAIJobTx(tx, AIJob{
				BatchID: batchID, CIK: t.CIK, Ticker: t.Ticker,
				Kind: "rollup", Trigger: "batch", Engine: autoEngine, DependsOn: diagIDs,
			}, ts); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return batchID, nil
}

// CancelAIBatch cancels all queued jobs in the active batch and marks the batch as
// cancelling (or cancelled immediately if no jobs are currently running).
func (s *Store) CancelAIBatch() (int, []int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()

	var batchID int64
	err = tx.QueryRow(`SELECT id FROM ai_batches WHERE finished_at='' ORDER BY id DESC LIMIT 1`).Scan(&batchID)
	if err == sql.ErrNoRows {
		return 0, nil, nil
	}
	if err != nil {
		return 0, nil, err
	}
	ts := now()
	res, err := tx.Exec(`UPDATE ai_jobs SET status='cancelled', finished_at=? WHERE batch_id=? AND status='queued'`, ts, batchID)
	if err != nil {
		return 0, nil, err
	}
	cancelled64, _ := res.RowsAffected()

	rows, err := tx.Query(`SELECT id FROM ai_jobs WHERE batch_id=? AND status='running'`, batchID)
	if err != nil {
		return 0, nil, err
	}
	var runningIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, nil, err
		}
		runningIDs = append(runningIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, nil, err
	}
	rows.Close()

	if len(runningIDs) == 0 {
		if _, err := tx.Exec(`UPDATE ai_batches SET status='cancelled', finished_at=? WHERE id=?`, ts, batchID); err != nil {
			return 0, nil, err
		}
	} else {
		if _, err := tx.Exec(`UPDATE ai_batches SET status='cancelling' WHERE id=?`, batchID); err != nil {
			return 0, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return int(cancelled64), runningIDs, nil
}

// LatestAIBatchStatus derives the UI-friendly BatchStatus from the latest batch and its DAG jobs.
func (s *Store) LatestAIBatchStatus() (*BatchStatus, error) {
	var b BatchStatus
	var engJSON, targJSON string
	var xp, ro int
	err := s.db.QueryRow(`SELECT id,started_at,finished_at,status,engines_json,xpulse,rollup,targets_json
		FROM ai_batches ORDER BY id DESC LIMIT 1`).
		Scan(&b.ID, &b.Started, &b.Finished, &b.Status, &engJSON, &xp, &ro, &targJSON)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(engJSON), &b.Engines)
	b.XPulse, b.Rollup = xp == 1, ro == 1
	var targets []BatchTarget
	_ = json.Unmarshal([]byte(targJSON), &targets)

	rows, err := s.db.Query(`SELECT id,batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,error,created_at,started_at,finished_at
		FROM ai_jobs WHERE batch_id=? ORDER BY id ASC`, b.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byCIK := map[int][]AIJob{}
	for rows.Next() {
		j, err := scanSingleAIJob(rows)
		if err != nil {
			return nil, err
		}
		byCIK[j.CIK] = append(byCIK[j.CIK], j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	b.Companies = make([]BatchCompany, 0, len(targets))
	for _, t := range targets {
		jobs := byCIK[t.CIK]
		bc := BatchCompany{CIK: t.CIK, Ticker: t.Ticker, Step: deriveBatchStep(jobs)}
		for _, j := range jobs {
			if j.Status == "failed" && j.Error != "" {
				switch j.Kind {
				case "xpulse":
					bc.Errors = append(bc.Errors, "X 舆情："+j.Error)
				case "diagnosis":
					bc.Errors = append(bc.Errors, j.Engine+" 诊断："+j.Error)
				case "rollup":
					bc.Errors = append(bc.Errors, "汇总："+j.Error)
				default:
					bc.Errors = append(bc.Errors, j.Error)
				}
			}
		}
		b.Companies = append(b.Companies, bc)
	}
	return &b, nil
}

func deriveBatchStep(jobs []AIJob) string {
	if len(jobs) == 0 {
		return "waiting"
	}
	isTerm := func(st string) bool { return st == "done" || st == "failed" || st == "cancelled" }
	allTerm := true
	allCancelled := true
	for _, j := range jobs {
		if !isTerm(j.Status) {
			allTerm = false
		}
		if j.Status != "cancelled" {
			allCancelled = false
		}
	}
	if allCancelled {
		return "cancelled"
	}
	if allTerm {
		return "done"
	}
	var xpDone, diagRunning, diagAnyTerm, diagAllTerm, diagQueued, rollupRunning, rollupQueued bool
	diagAllTerm = true
	for _, j := range jobs {
		switch j.Kind {
		case "xpulse":
			if j.Status == "running" {
				return "xpulse"
			}
			if isTerm(j.Status) {
				xpDone = true
			}
		case "diagnosis":
			if j.Status == "running" {
				diagRunning = true
			}
			if isTerm(j.Status) {
				diagAnyTerm = true
			} else {
				diagAllTerm = false
			}
			if j.Status == "queued" {
				diagQueued = true
			}
		case "rollup":
			if j.Status == "running" {
				rollupRunning = true
			}
			if j.Status == "queued" {
				rollupQueued = true
			}
		}
	}
	if rollupRunning || (diagAllTerm && rollupQueued) {
		return "rollup"
	}
	if diagRunning || (diagAnyTerm && diagQueued) || (xpDone && diagQueued) {
		return "diagnosis"
	}
	return "waiting"
}

// PendingAIJobs returns queued and running jobs for cik ordered oldest first.
func (s *Store) PendingAIJobs(cik int) ([]AIJob, error) {
	rows, err := s.db.Query(`SELECT id,batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,error,created_at,started_at,finished_at
		FROM ai_jobs WHERE cik=? AND status IN ('queued','running') ORDER BY id ASC`, cik)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AIJob
	for rows.Next() {
		j, err := scanSingleAIJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// AIQueueSnapshot returns the total queued+running count and all currently running jobs.
func (s *Store) AIQueueSnapshot() (int, []*AIJob, error) {
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM ai_jobs WHERE status IN ('queued','running')`).Scan(&total); err != nil {
		return 0, nil, err
	}
	rows, err := s.db.Query(`SELECT id,batch_id,cik,ticker,kind,skill_id,trigger,engine,auto,depends_on_json,status,error,created_at,started_at,finished_at
		FROM ai_jobs WHERE status='running' ORDER BY id ASC`)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var running []*AIJob
	for rows.Next() {
		j, err := scanSingleAIJob(rows)
		if err != nil {
			return 0, nil, err
		}
		running = append(running, &j)
	}
	return total, running, rows.Err()
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAIJob(s rowScanner) (AIJob, error) {
	var j AIJob
	var auto int
	var deps string
	if err := s.Scan(&j.ID, &j.BatchID, &j.CIK, &j.Ticker, &j.Kind, &j.SkillID, &j.Trigger, &j.Engine, &auto, &deps, &j.Status, &j.Error, &j.CreatedAt); err != nil {
		return j, err
	}
	j.Auto = auto == 1
	_ = json.Unmarshal([]byte(deps), &j.DependsOn)
	return j, nil
}

func scanSingleAIJob(s rowScanner) (AIJob, error) {
	var j AIJob
	var auto int
	var deps string
	if err := s.Scan(&j.ID, &j.BatchID, &j.CIK, &j.Ticker, &j.Kind, &j.SkillID, &j.Trigger, &j.Engine, &auto, &deps, &j.Status, &j.Error, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
		return j, err
	}
	j.Auto = auto == 1
	_ = json.Unmarshal([]byte(deps), &j.DependsOn)
	return j, nil
}

// Unused import guard for slices in case future helpers sort jobs.
var _ = slices.Sort[[]int64]
