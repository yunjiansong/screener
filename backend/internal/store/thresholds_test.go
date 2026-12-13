package store

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"stockscreener/internal/config"
)

func TestScreenConfigPersistsOnlyThresholds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screen.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	base := config.Default()
	base.SECUserAgent = "private-contact"
	base.Dislocation.ExcludeSectors = []string{"private-exclusion"}
	base.Convexity.ReviewedCashAllocators = []string{"private-review"}
	base.Dislocation.MaxDrawdown = -0.25
	got, rev, err := s.ScreenConfig(base)
	if err != nil || rev != 0 || !reflect.DeepEqual(got, base) {
		t.Fatalf("expected unmodified file settings at revision 0, got revision %d, err %v", rev, err)
	}
	v := base.Thresholds()
	v.Dislocation.MaxDrawdown = -0.2
	if ok, err := s.SetThresholds(v, 1); err != nil || ok {
		t.Fatalf("update before first save = %v, %v", ok, err)
	}
	if ok, err := s.SetThresholds(v, rev); err != nil || !ok {
		t.Fatalf("initial save = %v, %v", ok, err)
	}
	var raw string
	if err := s.db.QueryRow(`SELECT values_json FROM screen_thresholds`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "private-") {
		t.Fatal("non-editable deployment settings persisted with thresholds")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	base.SECUserAgent = "changed-contact"
	base.Dislocation.ExcludeSectors = []string{"new-exclusion"}
	got, rev, err = s.ScreenConfig(base)
	if err != nil || rev != 1 || !reflect.DeepEqual(got, base.WithThresholds(v)) {
		t.Fatalf("saved settings not restored, revision %d, err %v", rev, err)
	}
	invalid := v
	invalid.Dislocation.MaxDrawdown = 0.2
	if ok, err := s.SetThresholds(invalid, rev); ok || err == nil {
		t.Fatal("invalid positive drawdown saved")
	}
	got, rev, err = s.ScreenConfig(base)
	if err != nil || rev != 1 || got.Dislocation.MaxDrawdown != -0.2 {
		t.Fatalf("invalid write changed saved state, revision %d, err %v", rev, err)
	}
}

func TestThresholdConcurrentSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screen.db")
	var writers [2]*Store
	for i := range writers {
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		writers[i] = s
	}
	type result struct {
		saved    bool
		err      error
		drawdown float64
	}
	base := config.Default()
	for rev := int64(0); rev <= 1; rev++ {
		start := make(chan struct{})
		done := make(chan result, len(writers))
		for i, s := range writers {
			go func() {
				v := base.Thresholds()
				v.Dislocation.MaxDrawdown = []float64{-0.15, -0.35}[i]
				<-start
				ok, err := s.SetThresholds(v, rev)
				done <- result{ok, err, v.Dislocation.MaxDrawdown}
			}()
		}
		close(start)
		saves, want := 0, 0.0
		for range writers {
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			if r.saved {
				saves++
				want = r.drawdown
			}
		}
		got, current, err := writers[0].ScreenConfig(base)
		if err != nil || saves != 1 || current != rev+1 || got.Dislocation.MaxDrawdown != want {
			t.Fatalf("revision=%d saved=%d drawdown=%v want=%v err=%v", current, saves, got.Dislocation.MaxDrawdown, want, err)
		}
	}
}

func TestRunThresholdsUseHistoricalRules(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "screen.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, raw := range []any{nil, map[string]any{}, map[string]any{"secUserAgent": "private-contact"}} {
		id, err := s.StartRun(raw)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := s.RunThresholds(id); err != nil || v != nil {
			t.Fatalf("missing rules returned %+v, %v", v, err)
		}
	}
	legacy := json.RawMessage(`{"secUserAgent":"private-contact","dislocation":{"maxDrawdown":-0.3,"excludeSectors":["private-exclusion"]},"convexity":{"fcfShock":0.2}}`)
	id, err := s.StartRun(legacy)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.RunThresholds(id)
	if err != nil || v == nil || v.Dislocation.MaxDrawdown != -0.3 || v.Convexity.TroughMultiple != 10 {
		t.Fatalf("unexpected historical thresholds %+v, %v", v, err)
	}
	out, err := json.Marshal(v)
	if err != nil || strings.Contains(string(out), "private-") {
		t.Fatal("run projection should omit private settings")
	}
	current := config.Default()
	current.Convexity.TroughMultiple = 8
	id, err = s.StartRun(current)
	if err != nil {
		t.Fatal(err)
	}
	v, err = s.RunThresholds(id)
	if err != nil || v == nil || !reflect.DeepEqual(*v, current.Thresholds()) {
		t.Fatalf("unexpected new run thresholds %+v, %v", v, err)
	}
}
