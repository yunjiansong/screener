package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"

	"stockscreener/internal/model"
	"stockscreener/internal/screen"
)

func sampleEval(price float64, capex float64) *screen.Evaluation {
	c := model.Company{
		CIK:      101,
		Ticker:   "ACME",
		Name:     "Acme Corp",
		Currency: "USD",
		Taxonomy: "us-gaap",
		Years: []model.Year{
			{End: "2024-12-31", Revenue: model.F(1000), OCF: model.F(200), Capex: model.F(capex), FCF: model.F(200 - capex)},
		},
		TTM: []model.Year{
			{End: "2025-06-30", TTM: true, Source: "yahoo", Revenue: model.F(1100), OCF: model.F(220), Capex: model.F(capex), FCF: model.F(220 - capex)},
		},
	}
	return &screen.Evaluation{
		Company:   c,
		Sector:    "Technology",
		Industry:  "Software",
		Stage:     3,
		Score:     80,
		Quality:   &screen.Quality{Score: 80},
		Valuation: &screen.Valuation{Price: price, MarketCapUSD: price * 100},
		Quote:     &screen.MarketQuote{Price: price, Date: "2026-12-01", Cap: price * 100},
	}
}

func TestFilingHashStableAcrossPriceRefreshAndCompanyTablesSynced(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	runID, err := st.StartRun(map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	e1 := sampleEval(50, 20)
	if err := st.SaveEvaluations(runID, []*screen.Evaluation{e1}); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(runID, nil, map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if e1.FilingHash == "" || e1.SnapshotID == "" {
		t.Fatalf("expected sealed FilingHash and SnapshotID, got %q / %q", e1.FilingHash, e1.SnapshotID)
	}

	// Price changes -> SnapshotID changes, FilingHash stays identical.
	e2 := sampleEval(42, 20)
	if err := st.ReplaceEvaluationWithSource(runID, e2, "nasdaq"); err != nil {
		t.Fatal(err)
	}
	if e2.FilingHash != e1.FilingHash {
		t.Fatalf("FilingHash changed on price-only refresh: %q vs %q", e1.FilingHash, e2.FilingHash)
	}
	if e2.SnapshotID == e1.SnapshotID {
		t.Fatalf("SnapshotID did not change on price refresh")
	}

	var archived int
	if err := st.db.QueryRow("SELECT COUNT(*) FROM evaluation_snapshots WHERE id IN (?, ?)", e1.SnapshotID, e2.SnapshotID).Scan(&archived); err != nil || archived != 2 {
		t.Fatalf("single-company refresh lost a sealed snapshot: count=%d err=%v", archived, err)
	}

	// Financial fact changes (e.g. 6-K capex override) -> FilingHash changes.
	e3 := sampleEval(42, 35)
	if err := st.ReplaceEvaluationWithSource(runID, e3, "manual"); err != nil {
		t.Fatal(err)
	}
	if e3.FilingHash == e2.FilingHash {
		t.Fatalf("FilingHash did not change when capex changed")
	}

	// LookupTicker uses company_facts index without deserializing evaluations.
	cik, ticker, ok := st.LookupTicker("acme")
	if !ok || cik != 101 || ticker != "ACME" {
		t.Fatalf("LookupTicker = (%d, %q, %v), want (101, ACME, true)", cik, ticker, ok)
	}

	// YahooTTMFacts recovers Yahoo TTM from company_facts.
	ttms, err := st.YahooTTMFacts()
	if err != nil || ttms[101].End != "2025-06-30" || *ttms[101].Capex != 35 {
		t.Fatalf("YahooTTMFacts = %+v, err=%v", ttms, err)
	}

	// CompanyMarket reflects latest source & price, and UpsertCompanyMarketQuote updates it.
	mkt, err := st.CompanyMarket(101)
	if err != nil || mkt == nil || mkt.Price != 42 || mkt.Source != "manual" {
		t.Fatalf("CompanyMarket = %+v, err=%v", mkt, err)
	}
	if err := st.UpsertCompanyMarketQuote(101, "ACME", 45.5, 4550, "2026-12-06", "alerts"); err != nil {
		t.Fatal(err)
	}
	mkt, err = st.CompanyMarket(101)
	if err != nil || mkt.Price != 45.5 || mkt.Source != "alerts" || mkt.Sector != "Technology" {
		t.Fatalf("CompanyMarket after alert update = %+v, err=%v", mkt, err)
	}

	// WatchItem single-row lookup.
	if err := st.AddWatch(101, "ACME", "Acme Corp", 3, nil); err != nil {
		t.Fatal(err)
	}
	w, err := st.WatchItem(101)
	if err != nil || w == nil || w.Ticker != "ACME" {
		t.Fatalf("WatchItem(101) = %+v, err=%v", w, err)
	}
	if missing, err := st.WatchItem(999); err != nil || missing != nil {
		t.Fatalf("WatchItem(999) = (%+v, %v), want (nil, nil)", missing, err)
	}
}

func TestMigrationV2BackfillsFilingHashFromLegacySnapshots(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a pre-v2 database (user_version = 0) with legacy snapshot_id on ai_diagnosis & skill_runs.
	legacyEval := sampleEval(50, 20)
	legacyEval.SnapshotID = "legacy-snap-001"
	wantFiling := legacyEval.Company.FilingHash()
	det, _ := json.Marshal(legacyEval)
	sum, _ := json.Marshal(Summarize(legacyEval))

	setup := []string{
		schema, alertsSchema, aiSchema, skillsSchema, quarterlySchema,
		`ALTER TABLE ai_diagnosis ADD COLUMN snapshot_id TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE ai_diagnosis ADD COLUMN meta_json TEXT NOT NULL DEFAULT '{}'`,
		`ALTER TABLE skill_runs ADD COLUMN snapshot_id TEXT NOT NULL DEFAULT ''`,
		`INSERT INTO runs(id,started_at,finished_at,status,message,config_json,funnel_json) VALUES(1,'2026-12-01','2026-12-01','done','ok','{}','{}')`,
	}
	for _, q := range setup {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO evaluations VALUES(1,101,'ACME',3,80,?,?)`, string(sum), string(det)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO evaluation_snapshots VALUES('legacy-snap-001',?)`, string(det)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO ai_diagnosis(cik,ticker,at,kind,trigger,engine,snapshot_id) VALUES(101,'ACME','2026-12-01','diagnosis','manual','codex','legacy-snap-001')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO skill_runs(skill_id,skill_name,instructions,cik,ticker,at,engine,snapshot_id) VALUES(-1,'质量','inst',101,'ACME','2026-12-01','codex','legacy-snap-001')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	var ver int
	if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != currentSchemaVersion {
		t.Fatalf("user_version = %d, want %d (err=%v)", ver, currentSchemaVersion, err)
	}
	ds, err := st.Diagnoses(101, "diagnosis", 5)
	if err != nil || len(ds) != 1 || ds[0].FilingHash != wantFiling {
		t.Fatalf("backfilled diagnosis = %+v, want filingHash=%q (err=%v)", ds, wantFiling, err)
	}
	srs, err := st.SkillRuns(101, 5)
	if err != nil || len(srs) != 1 || srs[0].FilingHash != wantFiling {
		t.Fatalf("backfilled skill_run = %+v, want filingHash=%q (err=%v)", srs, wantFiling, err)
	}
	if cik, _, ok := st.LookupTicker("ACME"); !ok || cik != 101 {
		t.Fatalf("backfilled company_facts missing ACME")
	}
}

func TestAIJobsDAGBatchCancelAndCrashRecovery(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "jobs.db")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Standalone deduplication while queued/running.
	id1, added, err := st.EnqueueAIJob(AIJob{CIK: 10, Ticker: "AAPL", Kind: "diagnosis", Trigger: "manual", Engine: "codex"})
	if err != nil || !added || id1 == 0 {
		t.Fatalf("EnqueueAIJob first = (%d, %v, %v)", id1, added, err)
	}
	if _, dupAdded, err := st.EnqueueAIJob(AIJob{CIK: 10, Ticker: "AAPL", Kind: "diagnosis", Trigger: "manual", Engine: "codex"}); err != nil || dupAdded {
		t.Fatalf("duplicate EnqueueAIJob = (%v, %v), want false", dupAdded, err)
	}
	// Finish standalone job so queue is clean for batch test.
	claimed, err := st.ClaimNextAIJob("codex")
	if err != nil || claimed == nil || claimed.ID != id1 {
		t.Fatalf("ClaimNextAIJob = (%+v, %v)", claimed, err)
	}
	if _, err := st.FinishAIJob(id1, nil); err != nil {
		t.Fatal(err)
	}

	// Create 2-company batch DAG: xpulse -> (codex, agy) -> rollup.
	batchID, err := st.CreateAIBatch([]BatchTarget{{CIK: 101, Ticker: "ACME"}, {CIK: 102, Ticker: "BETA"}}, []string{"codex", "agy"}, true, true, "codex")
	if err != nil || batchID == 0 {
		t.Fatalf("CreateAIBatch = (%d, %v)", batchID, err)
	}
	// Second concurrent batch must be refused.
	if _, err := st.CreateAIBatch([]BatchTarget{{CIK: 103, Ticker: "GAMMA"}}, []string{"codex"}, false, false, "codex"); err == nil {
		t.Fatal("expected concurrent batch to be rejected")
	}

	// Before xpulse completes, codex/agy cannot claim diagnosis jobs.
	if j, err := st.ClaimNextAIJob("codex"); err != nil || j != nil {
		t.Fatalf("expected codex blocked by xpulse, got (%+v, %v)", j, err)
	}
	if j, err := st.ClaimNextAIJob("agy"); err != nil || j != nil {
		t.Fatalf("expected agy blocked by xpulse, got (%+v, %v)", j, err)
	}

	// Grok claims ACME xpulse.
	xp1, err := st.ClaimNextAIJob("grok")
	if err != nil || xp1 == nil || xp1.CIK != 101 || xp1.Kind != "xpulse" {
		t.Fatalf("grok ClaimNextAIJob = (%+v, %v)", xp1, err)
	}
	bs, err := st.LatestAIBatchStatus()
	if err != nil || bs.Companies[0].Step != "xpulse" || bs.Companies[1].Step != "waiting" {
		t.Fatalf("batch status during xpulse = %+v, err=%v", bs, err)
	}
	if _, err := st.FinishAIJob(xp1.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Now ACME's codex and agy diagnoses are unblocked (even before BETA's xpulse).
	dCodex, err := st.ClaimNextAIJob("codex")
	if err != nil || dCodex == nil || dCodex.CIK != 101 || dCodex.Kind != "diagnosis" {
		t.Fatalf("codex ClaimNextAIJob = (%+v, %v)", dCodex, err)
	}
	dAgy, err := st.ClaimNextAIJob("agy")
	if err != nil || dAgy == nil || dAgy.CIK != 101 || dAgy.Kind != "diagnosis" {
		t.Fatalf("agy ClaimNextAIJob = (%+v, %v)", dAgy, err)
	}
	// Rollup must still wait until BOTH diagnoses complete.
	if _, err := st.FinishAIJob(dCodex.ID, nil); err != nil {
		t.Fatal(err)
	}
	if j, err := st.ClaimNextAIJob("codex"); err != nil || j != nil {
		t.Fatalf("rollup claimed prematurely before agy finished: %+v", j)
	}
	if _, err := st.FinishAIJob(dAgy.ID, nil); err != nil {
		t.Fatal(err)
	}

	// Rollup is now runnable.
	ro, err := st.ClaimNextAIJob("codex")
	if err != nil || ro == nil || ro.CIK != 101 || ro.Kind != "rollup" {
		t.Fatalf("codex rollup ClaimNextAIJob = (%+v, %v)", ro, err)
	}
	if _, err := st.FinishAIJob(ro.ID, nil); err != nil {
		t.Fatal(err)
	}
	bs, err = st.LatestAIBatchStatus()
	if err != nil || bs.Companies[0].Step != "done" || bs.Finished != "" {
		t.Fatalf("batch status after ACME done = %+v, err=%v", bs, err)
	}

	// Simulate crash while BETA's xpulse is running.
	xp2, err := st.ClaimNextAIJob("grok")
	if err != nil || xp2 == nil || xp2.CIK != 102 || xp2.Kind != "xpulse" {
		t.Fatalf("grok ClaimNextAIJob BETA = (%+v, %v)", xp2, err)
	}
	if err := st.RecoverRunningAIJobs(); err != nil {
		t.Fatal(err)
	}
	// Re-claim BETA xpulse after crash recovery.
	xp2Recovered, err := st.ClaimNextAIJob("grok")
	if err != nil || xp2Recovered == nil || xp2Recovered.ID != xp2.ID {
		t.Fatalf("expected BETA xpulse re-queued after recovery, got %+v (err=%v)", xp2Recovered, err)
	}

	// Cancel active batch while BETA xpulse is running: remaining queued jobs cancelled, batch becomes 'cancelling'.
	cancelled, runningIDs, err := st.CancelAIBatch()
	if err != nil || cancelled != 3 || len(runningIDs) != 1 || runningIDs[0] != xp2.ID {
		t.Fatalf("CancelAIBatch = (%d, %v, %v), want (3, [%d], nil)", cancelled, runningIDs, err, xp2.ID)
	}
	bs, err = st.LatestAIBatchStatus()
	if err != nil || bs.Status != "cancelling" || bs.Finished != "" {
		t.Fatalf("batch status while cancelling = %+v, err=%v", bs, err)
	}
	// Once running job wraps up, batch finalizes as 'cancelled'.
	if _, err := st.FinishAIJob(xp2.ID, nil); err != nil {
		t.Fatal(err)
	}
	bs, err = st.LatestAIBatchStatus()
	if err != nil || bs.Status != "cancelled" || bs.Finished == "" {
		t.Fatalf("batch status after wrap-up = %+v, err=%v", bs, err)
	}
}

func TestMissingCashFlowIsNotHighLeverage(t *testing.T) {
	e := sampleEval(50, 20)
	e.Quality.NetDebtToFCF = nil
	e.Stage = 0
	e.Checks = []screen.Check{{Layer: 1, Name: "净债务/平均FCF", Value: "资本开支待核验"}}
	if got := Summarize(e).FailedReason; got != "资本开支待核验" {
		t.Fatal(got)
	}
	e.Quality.NetDebtToFCF = model.F(8)
	e.Checks[0].Value = "8.0x"
	if got := Summarize(e).FailedReason; got != "净债务倍数过高" {
		t.Fatal(got)
	}
}

func TestPromoteValueParamsIsAtomic(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	defaults, own := json.RawMessage(`{"mos":0.3}`), json.RawMessage(`{"own":10}`)
	if err := st.SaveDefaultAndCompanyParams(101, defaults, own); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.Exec("CREATE TRIGGER fail_company BEFORE DELETE ON value_params WHEN OLD.cik=101 BEGIN SELECT RAISE(ABORT, 'test write failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveDefaultAndCompanyParams(101, json.RawMessage(`{"mos":0.1}`), nil); err == nil {
		t.Fatal("expected second write to fail")
	}
	for cik, want := range map[int]json.RawMessage{0: defaults, 101: own} {
		got, err := st.ValueParams(cik)
		if err != nil || string(got) != string(want) {
			t.Errorf("after failed promotion, cik %d had %s, err %v", cik, got, err)
		}
	}
}

func TestMarketQuoteDoesNotCombineDifferentTradingDays(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "quotes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	id, err := st.StartRun(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := sampleEval(25, 1)
	if err := st.SaveEvaluations(id, []*screen.Evaluation{e}); err != nil {
		t.Fatal(err)
	}
	e.Quote = &screen.MarketQuote{Price: 30, Date: "2026-12-02"}
	if err := st.ReplaceEvaluation(id, e); err != nil {
		t.Fatal(err)
	}
	check := func(price float64, date string) {
		t.Helper()
		m, err := st.CompanyMarket(e.CIK)
		if err != nil || m == nil || m.Price != price || m.QuoteDate != date || m.MarketCapUSD != 0 || m.Quote == nil || m.Quote.Cap != 0 || m.Quote.Price != price || m.Quote.Date != date {
			t.Fatalf("stale cap or mismatched price %+v, %v", m, err)
		}
	}
	check(30, e.Quote.Date)
	if err := st.UpsertCompanyMarketQuote(e.CIK, e.Ticker, 31, 0, "2026-12-03", "alerts"); err != nil {
		t.Fatal(err)
	}
	check(31, "2026-12-03")
}
