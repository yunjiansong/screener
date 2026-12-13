package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/model"
	"stockscreener/internal/pipeline"
	"stockscreener/internal/screen"
)

func (s *Server) singleRefresh(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ticker := strings.ToUpper(r.PathValue("ticker"))
		if _, busy := s.refreshing.LoadOrStore(ticker, true); busy {
			http.Error(w, "该公司正在更新，请稍后重试", http.StatusConflict)
			return
		}
		defer s.refreshing.Delete(ticker)
		next(w, r)
	}
}

func (s *Server) refreshCompany(w http.ResponseWriter, r *http.Request) {
	runID, prev, cfg, ok := s.latestEvaluation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	e, source, warning, err := pipeline.RefreshCompanyWith(ctx, cfg, s.gw, prev)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if err := s.st.ReplaceEvaluationWithSource(runID, e, source); err != nil {
		fail(w, err)
		return
	}
	s.peers.reset()
	writeJSON(w, map[string]any{"evaluation": e, "source": source, "warning": warning, "checkedAt": time.Now().UTC()})
}

// refreshQuarterly: POST /api/companies/{ticker}/quarterly. A foreign filer's latest TTM from
// Yahoo quarterly figures, re-evaluated into the latest run; later screens keep doing it.
func (s *Server) refreshQuarterly(w http.ResponseWriter, r *http.Request) {
	runID, prev, cfg, ok := s.latestEvaluation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	e, err := pipeline.RefreshQuarterlyWith(ctx, cfg, s.gw, prev)
	switch {
	case errors.Is(err, pipeline.ErrHasQuarterly):
		http.Error(w, err.Error(), http.StatusConflict)
		return
	case errors.Is(err, pipeline.ErrNoQuarterly):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	case err != nil:
		fail(w, err)
		return
	}
	if err := s.st.ReplaceEvaluationWithSource(runID, e, "yahoo"); err != nil {
		fail(w, err)
		return
	}
	if err := s.st.MarkQuarterly(e.CIK, e.Ticker); err != nil {
		fail(w, err)
		return
	}
	s.peers.reset()
	last := e.Latest()
	writeJSON(w, map[string]any{"end": last.End, "stage": e.Stage, "prevStage": prev.Stage})
}

// latestEvaluation loads the path's company from the latest finished run (writing the
// error response itself when it can't).
func (s *Server) latestEvaluation(w http.ResponseWriter, r *http.Request) (int64, *screen.Evaluation, config.Config, bool) {
	run, err := s.st.LatestDoneRun()
	if err != nil || run == nil {
		http.NotFound(w, r)
		return 0, nil, config.Config{}, false
	}
	raw, err := s.st.Detail(run.ID, strings.ToUpper(r.PathValue("ticker")))
	if err != nil || raw == nil {
		http.NotFound(w, r)
		return 0, nil, config.Config{}, false
	}
	var e screen.Evaluation
	if err := json.Unmarshal(raw, &e); err != nil {
		fail(w, err)
		return 0, nil, config.Config{}, false
	}
	cfg, _, err := s.st.ScreenConfig(s.cfg)
	if err != nil {
		fail(w, err)
		return 0, nil, config.Config{}, false
	}
	return run.ID, &e, cfg, true
}

// refreshPrice: POST /api/companies/{ticker}/price. Re-evaluates the company on the latest
// Yahoo price into the latest run (financials unchanged).
func (s *Server) refreshPrice(w http.ResponseWriter, r *http.Request) {
	runID, prev, cfg, ok := s.latestEvaluation(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	e, src, err := pipeline.RefreshPriceWith(ctx, cfg, s.gw, prev)
	if errors.Is(err, pipeline.ErrNoValuation) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if err := s.st.ReplaceEvaluationWithSource(runID, e, src); err != nil {
		fail(w, err)
		return
	}
	s.peers.reset()
	out := map[string]any{"stage": e.Stage, "prevStage": prev.Stage, "source": src}
	if v := e.Valuation; v != nil {
		out["price"] = v.Price
	}
	if v := prev.Valuation; v != nil {
		out["prevPrice"] = v.Price
	}
	writeJSON(w, out)
}

func (s *Server) sixK(w http.ResponseWriter, r *http.Request) {
	run, prev, cfg, ok := s.latestEvaluation(w, r)
	if !ok {
		return
	}
	var input struct {
		model.QuarterOverride
		Records    []model.QuarterOverride `json:"records,omitempty"`
		Snapshot   string                  `json:"snapshot_id,omitempty"`
		FilingHash string                  `json:"filing_hash,omitempty"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		http.Error(w, "无效补录数据", 400)
		return
	}
	// Accept optimistic concurrency check against either filing_hash (preferred) or snapshot_id.
	matched := (input.FilingHash != "" && input.FilingHash == prev.FilingHash) ||
		(input.Snapshot != "" && input.Snapshot == prev.SnapshotID)
	if !matched {
		http.Error(w, "快照已变更，请刷新后重试", 409)
		return
	}
	var batch []model.QuarterOverride
	if len(input.Records) > 0 {
		batch = input.Records
	} else {
		batch = []model.QuarterOverride{input.QuarterOverride}
	}
	if len(batch) == 0 || len(batch) > 8 {
		http.Error(w, "单次补录条数需在 1–8 条之间", 422)
		return
	}
	for _, o := range batch {
		if _, err := time.Parse(time.DateOnly, o.End); err != nil || strings.TrimSpace(o.Source) == "" || (o.Capex == nil && o.SBC == nil && o.RestrictedCash == nil) {
			http.Error(w, "请填写财季日期、来源与至少一项核验金额", 422)
			return
		}
		for _, v := range []*float64{o.Capex, o.SBC, o.RestrictedCash} {
			if v != nil && *v < 0 {
				http.Error(w, "请使用非负原币金额", 422)
				return
			}
		}
	}
	if len(prev.TTM) == 0 || prev.Latest().Source != "yahoo" {
		http.Error(w, "当前财季没有可补录的季度明细", 422)
		return
	}
	y := &prev.TTM[len(prev.TTM)-1]
	for _, o := range batch {
		for _, old := range y.Overrides {
			if old.End == o.End {
				if o.Capex == nil {
					o.Capex = old.Capex
				}
				if o.SBC == nil {
					o.SBC = old.SBC
				}
				if o.RestrictedCash == nil {
					o.RestrictedCash = old.RestrictedCash
				}
			}
		}
		y.Overrides = append(y.Overrides, o)
	}
	e, err := pipeline.RebuildQuarterlyWith(r.Context(), cfg, s.gw, prev)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	for _, o := range batch {
		if !slices.ContainsFunc(e.Latest().Overrides, func(x model.QuarterOverride) bool { return x.End == o.End }) {
			http.Error(w, "日期必须属于最近连续四个财季", 422)
			return
		}
	}
	if err = s.st.ReplaceEvaluation(run, e); err != nil {
		fail(w, err)
		return
	}
	s.peers.reset()
	writeJSON(w, map[string]any{"evaluation": e})
}
