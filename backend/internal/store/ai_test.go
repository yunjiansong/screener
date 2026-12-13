package store

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"stockscreener/internal/screen"
)

func TestAIBriefsFollowRunFiling(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	runID, err := st.StartRun(nil)
	if err != nil {
		t.Fatal(err)
	}
	e := sampleEval(80, 50)
	if err := st.SaveEvaluations(runID, []*screen.Evaluation{e}); err != nil {
		t.Fatal(err)
	}
	save := func(kind, engine, at, filing, snapshot, result string) {
		t.Helper()
		_, err := st.SaveDiagnosis(Diagnosis{CIK: e.CIK, Kind: kind, Engine: engine, At: at, FilingHash: filing, SnapshotID: snapshot, Result: json.RawMessage(result)})
		if err != nil {
			t.Fatal(err)
		}
	}
	save("diagnosis", "codex", "2026-05-01", e.FilingHash, "older-price", `{"stance":"unclear"}`)
	save("rollup", "claude", "2026-05-02", e.FilingHash, "", `{"stance":"unclear"}`)
	save("diagnosis", "agy", "2026-05-03", "", e.SnapshotID, `{"stance":"mispriced"}`)
	save("diagnosis", "grok", "2026-05-04", e.FilingHash, e.SnapshotID, `{"stance":"mispriced"}`)
	save("diagnosis", "claude", "2026-05-05", "other-filing", e.SnapshotID, `{"stance":"trap"}`)
	save("diagnosis", "codex", "2026-05-06", "", "", `{"stance":"trap"}`)
	save("xpulse", "grok", "2026-05-01", "other-filing", "", `{"sentimentScore":3}`)
	for _, legacy := range []bool{false, true} {
		if legacy {
			if _, err := st.db.Exec("UPDATE evaluations SET detail_json=json_remove(detail_json,'$.filingHash') WHERE run_id=?", runID); err != nil {
				t.Fatal(err)
			}
		}
		briefs, err := st.AIBriefs(runID)
		if err != nil {
			t.Fatal(err)
		}
		b := briefs[e.CIK]
		if b == nil || len(b.Engines) != 3 || b.Engines["codex"].Stance != "unclear" || b.Rollup != nil || b.XPulse == nil || *b.XPulse != 3 || b.Stance() != "mispriced" {
			t.Fatalf("legacy=%v, unexpected brief %+v", legacy, b)
		}
	}
	save("rollup", "claude", "2026-05-07", e.FilingHash, "", `{"stance":"fair"}`)
	briefs, err := st.AIBriefs(runID)
	if err != nil || briefs[e.CIK].Stance() != "fair" {
		t.Fatalf("latest rollup missing: %+v, %v", briefs, err)
	}
	other, err := st.AIBriefs(runID + 1)
	if err != nil || len(other) != 0 {
		t.Fatalf("unexpected entries in different run: %v, %v", other, err)
	}
}
