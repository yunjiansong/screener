// Package api serves the JSON API and the built frontend.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"stockscreener/internal/alerts"
	"stockscreener/internal/calendar"
	"stockscreener/internal/config"
	"stockscreener/internal/diagnose"
	"stockscreener/internal/gateway"
	"stockscreener/internal/pipeline"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
	"stockscreener/internal/trend"
)

type Server struct {
	cfg        config.Config
	st         *store.Store
	gw         *gateway.Gateway
	mu         sync.Mutex
	running    bool
	ctx        context.Context
	pc         profile.Clients
	Alerts     *alerts.Scanner
	AI         *diagnose.Runner
	cal        *calendar.Service
	refreshing sync.Map // tickers with a manual evaluation update in progress
	peers      peerCache
}

func New(ctx context.Context, cfg config.Config, st *store.Store) *Server {
	gw := gateway.New(cfg)
	pc := gw.ProfileClients()
	srv := &Server{cfg: cfg, st: st, gw: gw, ctx: ctx, pc: pc, Alerts: alerts.New(cfg, st, gw.Yahoo, pc), AI: diagnose.New(cfg, st, gw.Yahoo, pc),
		cal: calendar.New(gw.Browser, gw.SEC)}
	srv.Alerts.OnFired = srv.AI.AlertFired
	srv.AI.Peers = srv.peerPrompt
	return srv
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/runs", s.startRun)
	mux.HandleFunc("GET /api/config", s.getScreenConfig)
	mux.HandleFunc("GET /api/admin/thresholds", localAdmin(s.getThresholds))
	mux.HandleFunc("PUT /api/admin/thresholds", localAdmin(s.putThresholds))
	mux.HandleFunc("GET /api/companies", s.companies)
	mux.HandleFunc("GET /api/companies/{ticker}", s.company)
	mux.HandleFunc("GET /api/companies/{ticker}/peers", s.companyPeers)
	mux.HandleFunc("GET /api/companies/{ticker}/value-params", s.getValueParams)
	mux.HandleFunc("PUT /api/companies/{ticker}/value-params", s.putValueParams)
	mux.HandleFunc("PUT /api/value-params/default", s.putValueParams)
	mux.HandleFunc("PUT /api/companies/{ticker}/value-params/default", s.promoteValueParams)
	mux.HandleFunc("GET /api/home", s.home)
	mux.HandleFunc("GET /api/earnings", s.earnings)
	mux.HandleFunc("GET /api/falsify/metrics", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, screen.FalsifyMetricDefs) })
	mux.HandleFunc("GET /api/companies/{ticker}/profile", s.profile)
	mux.HandleFunc("GET /api/companies/{ticker}/sma", s.sma)
	mux.HandleFunc("PUT /api/judgements/{cik}", s.saveJudgement)
	mux.HandleFunc("DELETE /api/judgements/{cik}", s.deleteJudgement)
	mux.HandleFunc("GET /api/watchlist", s.watchlist)
	mux.HandleFunc("PUT /api/watchlist/{cik}", s.putWatch)
	mux.HandleFunc("DELETE /api/watchlist/{cik}", s.deleteWatch)
	mux.HandleFunc("GET /api/alerts/settings", s.getAlertSettings)
	mux.HandleFunc("PUT /api/alerts/settings", s.putAlertSettings)
	mux.HandleFunc("POST /api/alerts/scan", s.scanAlerts)
	mux.HandleFunc("POST /api/alerts/test", s.testAlert)
	mux.HandleFunc("GET /api/alerts/log", s.alertLog)
	mux.HandleFunc("GET /api/companies/{ticker}/diagnoses", s.diagnoses)
	mux.HandleFunc("POST /api/companies/{ticker}/diagnoses", s.requestDiagnosis)
	mux.HandleFunc("GET /api/companies/{ticker}/diagnoses/prompt", s.diagnosisPrompt)
	mux.HandleFunc("DELETE /api/diagnoses/{id}", s.deleteDiagnosis)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("POST /api/skills", s.saveSkill)
	mux.HandleFunc("PUT /api/skills/{id}", s.saveSkill)
	mux.HandleFunc("DELETE /api/skills/{id}", s.deleteSkill)
	mux.HandleFunc("GET /api/companies/{ticker}/skill-runs", s.skillRuns)
	mux.HandleFunc("POST /api/companies/{ticker}/skills/{id}/run", s.runSkill)
	mux.HandleFunc("GET /api/companies/{ticker}/skill-prompt", s.skillPrompt)
	mux.HandleFunc("DELETE /api/skill-runs/{id}", s.deleteSkillRun)
	mux.HandleFunc("POST /api/companies/{ticker}/refresh", s.singleRefresh(s.refreshCompany))
	mux.HandleFunc("POST /api/companies/{ticker}/six-k", s.singleRefresh(s.sixK))
	mux.HandleFunc("POST /api/companies/{ticker}/quarterly", s.singleRefresh(s.refreshQuarterly))
	mux.HandleFunc("POST /api/companies/{ticker}/price", s.singleRefresh(s.refreshPrice))
	mux.HandleFunc("GET /api/ai/status", s.aiStatus)
	mux.HandleFunc("PUT /api/ai/settings", s.putAISettings)
	mux.HandleFunc("POST /api/ai/batch", s.startAIBatch)
	mux.HandleFunc("DELETE /api/ai/batch", s.cancelAIBatch)
	mux.HandleFunc("/api/", http.NotFound)
	mux.Handle("/", spa(s.cfg.FrontendDir))
	return mux
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	latest, err := s.st.LatestRun()
	if err != nil {
		fail(w, err)
		return
	}
	done, err := s.st.LatestDoneRun()
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"latest": latest, "lastDone": done})
}

// startRun launches a screen in the background; only one runs at a time.
func (s *Server) startRun(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		http.Error(w, "已有筛选在运行", http.StatusConflict)
		return
	}
	cfg, version, err := s.st.ScreenConfig(s.cfg)
	if err != nil {
		fail(w, err)
		return
	}
	if requested := r.Header.Get("X-Threshold-Revision"); requested != "" && requested != strconv.FormatInt(version, 10) {
		http.Error(w, "阈值已被其他窗口修改，请重新加载后再筛选", http.StatusConflict)
		return
	}
	s.running = true
	go func() {
		defer func() { s.mu.Lock(); s.running = false; s.mu.Unlock() }()
		if _, err := pipeline.RunWith(s.ctx, cfg, s.st, s.gw, func(m string) { log.Println(m) }); err != nil {
			log.Println("筛选失败:", err)
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) companies(w http.ResponseWriter, r *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil {
		fail(w, err)
		return
	}
	if run == nil {
		writeJSON(w, map[string]any{"run": nil, "items": []any{}})
		return
	}
	minStage, _ := strconv.Atoi(r.URL.Query().Get("minStage"))
	items, err := s.st.Summaries(run.ID, minStage)
	if err != nil {
		fail(w, err)
		return
	}
	briefs, err := s.st.AIBriefs(run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	for i := range items {
		items[i].AI = briefs[items[i].CIK]
	}
	zh := s.st.ZhNames()
	for i := range items {
		items[i].NameZh = zh[items[i].CIK]
	}
	used, err := s.st.RunThresholds(run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	cfg, _, err := s.st.ScreenConfig(s.cfg)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"run": run, "items": items, "runThresholds": used,
		"thresholdsChanged": used != nil && *used != cfg.Thresholds()})
}

func (s *Server) company(w http.ResponseWriter, r *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil || run == nil {
		http.NotFound(w, r)
		return
	}
	detail, err := s.st.Detail(run.ID, strings.ToUpper(r.PathValue("ticker")))
	if err != nil {
		fail(w, err)
		return
	}
	if detail == nil {
		http.Error(w, "该代码不在本次筛选范围内（非 NYSE/Nasdaq 运营公司，或 SEC 无年度现金流数据）", http.StatusNotFound)
		return
	}
	var head struct {
		CIK int `json:"cik"`
	}
	_ = json.Unmarshal(detail, &head)
	var evaluation screen.Evaluation
	if err := json.Unmarshal(detail, &evaluation); err != nil {
		fail(w, err)
		return
	}
	pipeline.WithMarketContext(r.Context(), s.cfg, s.pc.Yahoo, &evaluation)
	j, err := s.st.Judgement(head.CIK)
	if err != nil {
		fail(w, err)
		return
	}
	watch, err := s.st.WatchItem(head.CIK)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"evaluation": evaluation, "judgement": j, "run": run, "watching": watch != nil,
		"nameZh": s.st.ZhNames()[head.CIK]})
}

// profile returns the business overview, revenue breakdown and news; slow on first view
// (several SEC/Wikipedia/news requests), cached afterwards.
func (s *Server) profile(w http.ResponseWriter, r *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil || run == nil {
		http.NotFound(w, r)
		return
	}
	detail, err := s.st.Detail(run.ID, strings.ToUpper(r.PathValue("ticker")))
	if err != nil || detail == nil {
		http.NotFound(w, r)
		return
	}
	var head struct {
		CIK    int    `json:"cik"`
		Ticker string `json:"ticker"`
		Name   string `json:"name"`
	}
	_ = json.Unmarshal(detail, &head)
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	writeJSON(w, profile.Build(ctx, s.pc, profile.Company{CIK: head.CIK, Ticker: head.Ticker, Name: head.Name}))
}

// sma serves daily/weekly simple moving averages from ~2 years of daily closes, fetched on
// demand for one company already in the latest run (no bulk download).
func (s *Server) sma(w http.ResponseWriter, r *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil || run == nil {
		http.NotFound(w, r)
		return
	}
	detail, err := s.st.Detail(run.ID, strings.ToUpper(r.PathValue("ticker")))
	if err != nil || detail == nil {
		http.NotFound(w, r)
		return
	}
	var head struct {
		Ticker string `json:"ticker"`
	}
	_ = json.Unmarshal(detail, &head)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	ch, err := s.pc.Yahoo.DailyHistory(ctx, head.Ticker)
	if err != nil {
		http.Error(w, "日线行情获取失败: "+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, trend.Build(ch, time.Now()))
}

var verdicts = map[string]bool{"": true, "external": true, "internal": true, "unsure": true, "watch": true, "reject": true}

func validReviewDate(value string) bool {
	if value == "" {
		return true
	}
	d, err := time.Parse(time.DateOnly, value)
	return err == nil && d.Year() > 0
}

func (s *Server) saveJudgement(w http.ResponseWriter, r *http.Request) {
	cik, err := strconv.Atoi(r.PathValue("cik"))
	if err != nil {
		http.Error(w, "无效的 cik 参数", http.StatusBadRequest)
		return
	}
	var j store.Judgement
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&j); err != nil || !verdicts[j.Verdict] || j.Ticker == "" || !validReviewDate(j.ReviewOn) {
		http.Error(w, "需要 ticker；verdict 为 external/internal/unsure/watch/reject 或留空；reviewOn 为 YYYY-MM-DD", http.StatusBadRequest)
		return
	}
	if len(j.FalsifyRules) > 10 {
		http.Error(w, "证伪条件最多 10 条", http.StatusBadRequest)
		return
	}
	for _, fr := range j.FalsifyRules {
		if !screen.ValidFalsifyRule(fr) {
			http.Error(w, "证伪条件格式不对", http.StatusBadRequest)
			return
		}
	}
	if j.Verdict == "" && j.ReviewOn == "" && strings.TrimSpace(j.Note+j.Worry+j.Why+j.Falsify) == "" && len(j.FalsifyRules) == 0 {
		http.Error(w, "请填写判断、笔记、复盘日期或证伪条件", http.StatusBadRequest)
		return
	}
	j.CIK = cik
	j.Snapshot = s.judgementSnapshot(r.Context(), cik, j)
	saved, err := s.st.SaveJudgement(j)
	if err != nil {
		fail(w, err)
		return
	}
	if j.Verdict == "watch" { // "加入观察" puts the company on the alert watchlist
		if err := s.addWatch(cik, j.Ticker, nil); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, saved)
}

func (s *Server) deleteJudgement(w http.ResponseWriter, r *http.Request) {
	cik, err := strconv.Atoi(r.PathValue("cik"))
	if err != nil {
		http.Error(w, "无效的 cik 参数", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteJudgement(cik); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// spa serves dir and falls back to index.html for client-side routes.
func spa(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Use buffered file serving. On restricted macOS hosts sendfile can
		// fail after the 512-byte content sniff, truncating the UI assets.
		w = struct{ http.ResponseWriter }{w}
		if _, err := os.Stat(filepath.Join(dir, filepath.Clean(r.URL.Path))); err != nil {
			http.ServeFile(w, r, filepath.Join(dir, "index.html"))
			return
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	log.Println("api error:", err)
	http.Error(w, err.Error(), http.StatusInternalServerError)
}

// ---------- watchlist & alerts ----------

func (s *Server) addWatch(cik int, ticker string, rules json.RawMessage) error {
	name, stage := "", 0
	if run, _ := s.st.LatestDoneRun(); run != nil {
		if raw, _ := s.st.DetailByCIK(run.ID, cik); raw != nil {
			var head struct {
				Name  string `json:"name"`
				Stage int    `json:"stage"`
			}
			_ = json.Unmarshal(raw, &head)
			name, stage = head.Name, head.Stage
		}
	}
	return s.st.AddWatch(cik, strings.ToUpper(ticker), name, stage, rules)
}

func (s *Server) watchlist(w http.ResponseWriter, _ *http.Request) {
	items, err := s.st.Watchlist()
	if err != nil {
		fail(w, err)
		return
	}
	raw, err := s.st.AlertSettings()
	if err != nil {
		fail(w, err)
		return
	}
	set := alerts.LoadSettings(raw)
	type row struct {
		store.WatchItem
		Effective alerts.Rules     `json:"effective"`
		Judgement *store.Judgement `json:"judgement"`
		AI        *store.Diagnosis `json:"ai"` // latest successful diagnosis
	}
	out := []row{}
	for _, it := range items {
		var over alerts.Rules
		_ = json.Unmarshal(it.Rules, &over)
		j, _ := s.st.Judgement(it.CIK)
		var ai *store.Diagnosis
		if ds, _ := s.st.Diagnoses(it.CIK, "diagnosis", 10); len(ds) > 0 {
			for i := range ds {
				if ds[i].Error == "" {
					ai = &ds[i]
					break
				}
			}
		}
		out = append(out, row{it, set.Defaults.Merge(over), j, ai})
	}
	writeJSON(w, map[string]any{"items": out, "defaults": set.Defaults})
}

func (s *Server) putWatch(w http.ResponseWriter, r *http.Request) {
	cik, err := strconv.Atoi(r.PathValue("cik"))
	if err != nil {
		http.Error(w, "无效的 cik 参数", http.StatusBadRequest)
		return
	}
	var body struct {
		Ticker string          `json:"ticker"`
		Rules  json.RawMessage `json:"rules"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&body); err != nil || body.Ticker == "" {
		http.Error(w, "需要 ticker", http.StatusBadRequest)
		return
	}
	if body.Rules != nil {
		var probe alerts.Rules
		if err := json.Unmarshal(body.Rules, &probe); err != nil {
			http.Error(w, "rules 格式不对："+err.Error(), http.StatusBadRequest)
			return
		}
		if err := probe.Validate(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := s.addWatch(cik, body.Ticker, body.Rules); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteWatch(w http.ResponseWriter, r *http.Request) {
	cik, err := strconv.Atoi(r.PathValue("cik"))
	if err != nil {
		http.Error(w, "无效的 cik 参数", http.StatusBadRequest)
		return
	}
	if err := s.st.RemoveWatch(cik); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) getAlertSettings(w http.ResponseWriter, _ *http.Request) {
	raw, err := s.st.AlertSettings()
	if err != nil {
		fail(w, err)
		return
	}
	set := alerts.LoadSettings(raw)
	hasPassword := set.SMTP.Password != ""
	set.SMTP.Password = "" // never sent back to the browser
	writeJSON(w, map[string]any{"settings": set, "hasPassword": hasPassword, "passwordFromEnv": os.Getenv("SMTP_PASSWORD") != ""})
}

func (s *Server) putAlertSettings(w http.ResponseWriter, r *http.Request) {
	var set alerts.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10)).Decode(&set); err != nil {
		http.Error(w, "设置格式不对："+err.Error(), http.StatusBadRequest)
		return
	}
	if set.IntervalHours < 1 || set.IntervalHours > int((1<<63-1)/time.Hour) || set.SMTP.Port < 1 || set.SMTP.Port > 65535 {
		http.Error(w, "请检查扫描间隔和 SMTP 端口", http.StatusBadRequest)
		return
	}
	if err := set.Defaults.Validate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if set.SMTP.Password == "" { // blank means "keep the stored one"
		raw, _ := s.st.AlertSettings()
		var old alerts.Settings
		if raw != nil && json.Unmarshal(raw, &old) == nil {
			set.SMTP.Password = old.SMTP.Password
		}
	}
	if err := s.st.SaveAlertSettings(set); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) scanAlerts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := s.Alerts.Scan(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeJSON(w, res)
}

func (s *Server) testAlert(w http.ResponseWriter, _ *http.Request) {
	delivery, err := s.Alerts.SendTest()
	if err != nil {
		http.Error(w, "发送失败："+err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, map[string]string{"delivery": delivery})
}

func (s *Server) alertLog(w http.ResponseWriter, _ *http.Request) {
	logs, err := s.st.AlertLogs(200)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, logs)
}

// ---------- AI diagnosis ----------

// cikOf resolves a ticker to its CIK via the indexed company_facts table (avoiding full
// detail_json deserialization).
func (s *Server) cikOf(ticker string) (int, string, bool) {
	return s.st.LookupTicker(ticker)
}

func (s *Server) diagnoses(w http.ResponseWriter, r *http.Request) {
	cik, _, ok := s.cikOf(r.PathValue("ticker"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	items, err := s.st.Diagnoses(cik, "", 100)
	if err != nil {
		fail(w, err)
		return
	}
	set := s.AI.Settings()
	pending := []diagnose.PendingJob{}
	for _, p := range s.AI.Pending(cik) {
		if p.Kind != "skill" { // skill jobs are listed with the skill results
			pending = append(pending, p)
		}
	}
	writeJSON(w, map[string]any{"items": items, "pending": pending, "engine": set.Engine})
}

func (s *Server) requestDiagnosis(w http.ResponseWriter, r *http.Request) {
	cik, ticker, ok := s.cikOf(r.PathValue("ticker"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	kind := r.URL.Query().Get("kind")
	if kind == "" {
		kind = "diagnosis"
	}
	if kind != "diagnosis" && kind != "rollup" && kind != "xpulse" && kind != "moat" || (r.URL.Query().Get("engine") != "" && !diagnose.ValidEngine(r.URL.Query().Get("engine"))) {
		http.Error(w, "kind 为 diagnosis、moat、rollup 或 xpulse；engine 为 codex、claude、agy 或 grok", http.StatusBadRequest)
		return
	}
	if !s.AI.Enqueue(cik, ticker, kind, "manual", r.URL.Query().Get("engine")) {
		http.Error(w, "已经在排队或进行中", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) diagnosisPrompt(w http.ResponseWriter, r *http.Request) {
	cik, _, ok := s.cikOf(r.PathValue("ticker"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	prompt, _, _, err := s.AI.Prompt(ctx, cik)
	if err != nil {
		fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(prompt))
}

func (s *Server) deleteDiagnosis(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "无效的 id 参数", http.StatusBadRequest)
		return
	}
	if err := s.st.DeleteDiagnosis(id); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) aiStatus(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.AI.Status(r.Context(), q.Get("light") != "1" || q.Get("engines") == "local"))
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9._:\-\[\]]{0,64}$`)

func (s *Server) putAISettings(w http.ResponseWriter, r *http.Request) {
	var set diagnose.Settings
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&set); err != nil || !modelName.MatchString(set.Model) ||
		!diagnose.ValidEngine(set.Engine) || !modelName.MatchString(set.XPulseModel) {
		http.Error(w, "设置格式不对：engine 为 codex、claude、agy 或 grok，model 只能含字母数字和 . _ - :", http.StatusBadRequest)
		return
	}
	if set.IntervalDays < 1 || set.MaxPerDay < 1 || set.TimeoutMinutes < 1 || set.TimeoutMinutes > int((1<<63-1)/time.Minute) {
		http.Error(w, "诊断间隔、每日上限和单次超时都必须是正整数", http.StatusBadRequest)
		return
	}
	if err := s.st.SaveAISettings(set); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// startAIBatch diagnoses the top-N candidates (or the given tickers) with several engines.
func (s *Server) startAIBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Top     int      `json:"top"`
		Tickers []string `json:"tickers"`
		Engines []string `json:"engines"`
		XPulse  bool     `json:"xpulse"`
		Rollup  bool     `json:"rollup"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil || len(body.Engines) == 0 ||
		body.Top < 0 || body.Top > 50 || (body.Top == 0 && len(body.Tickers) == 0) || len(body.Tickers) > 50 {
		http.Error(w, "需要 engines；top 为 1–50，或给 tickers", http.StatusBadRequest)
		return
	}
	for _, e := range body.Engines {
		if !diagnose.ValidEngine(e) {
			http.Error(w, "未知引擎 "+e, http.StatusBadRequest)
			return
		}
	}
	run, err := s.st.LatestDoneRun()
	if err != nil || run == nil {
		http.Error(w, "还没有完成的筛选", http.StatusConflict)
		return
	}
	var targets []diagnose.BatchTarget
	if len(body.Tickers) > 0 {
		for _, t := range body.Tickers {
			if cik, ticker, ok := s.cikOf(t); ok {
				targets = append(targets, diagnose.BatchTarget{CIK: cik, Ticker: ticker})
			}
		}
	} else {
		items, err := s.st.Summaries(run.ID, 3) // candidates, ordered by score
		if err != nil {
			fail(w, err)
			return
		}
		for _, it := range items[:min(body.Top, len(items))] {
			targets = append(targets, diagnose.BatchTarget{CIK: it.CIK, Ticker: it.Ticker})
		}
	}
	if len(targets) == 0 {
		http.Error(w, "没有可诊断的公司", http.StatusBadRequest)
		return
	}
	if err := s.AI.StartBatch(s.ctx, targets, body.Engines, body.XPulse, body.Rollup); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) cancelAIBatch(w http.ResponseWriter, _ *http.Request) {
	if err := s.AI.CancelBatch(); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- home workbench ----------

type homeRow struct {
	IsNew     bool                `json:"isNew,omitempty"`
	Falsified []screen.FalsifyHit `json:"falsified,omitempty"`
	ReviewDue string              `json:"reviewDue,omitempty"` // the review date, when it is today or past
}

// home returns what the list page needs beyond the summaries: today's to-dos and per-row flags.
func (s *Server) home(w http.ResponseWriter, _ *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil {
		fail(w, err)
		return
	}
	if run == nil {
		writeJSON(w, map[string]any{"rows": map[int]homeRow{}})
		return
	}
	rows := map[int]*homeRow{}
	row := func(cik int) *homeRow {
		if rows[cik] == nil {
			rows[cik] = &homeRow{}
		}
		return rows[cik]
	}
	type item struct {
		CIK    int    `json:"cik"`
		Ticker string `json:"ticker"`
		Text   string `json:"text"`
	}
	var falsified, review []item

	// New / removed candidates against the latest earlier run with a different candidate set
	// (re-running on unchanged data would otherwise always show zero).
	cur, err := s.st.Candidates(run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	var newIn, removed []item
	var baseline *store.Run
	if prev, err := s.st.DoneRunsBefore(run.ID); err == nil {
		for i := range prev {
			old, err := s.st.Candidates(prev[i].ID)
			if err != nil {
				break
			}
			var n, r []item
			for cik, t := range cur {
				if _, ok := old[cik]; !ok {
					n = append(n, item{cik, t, ""})
				}
			}
			for cik, t := range old {
				if _, ok := cur[cik]; !ok {
					r = append(r, item{cik, t, ""})
				}
			}
			if len(n)+len(r) > 0 {
				newIn, removed, baseline = n, r, &prev[i]
				break
			}
		}
	}
	for _, it := range newIn {
		row(it.CIK).IsNew = true
	}

	// Falsification conditions and review dates.
	today := time.Now().Format(time.DateOnly)
	js, err := s.st.JudgementsWithWork()
	if err != nil {
		fail(w, err)
		return
	}
	for _, j := range js {
		if j.ReviewOn != "" && j.ReviewOn <= today {
			row(j.CIK).ReviewDue = j.ReviewOn
			text := "复查日 " + j.ReviewOn
			var snap struct {
				Metrics map[string]float64 `json:"metrics"`
			}
			if json.Unmarshal(j.Snapshot, &snap) == nil && snap.Metrics["price"] > 0 {
				if raw, _ := s.st.DetailByCIK(run.ID, j.CIK); raw != nil {
					var e screen.Evaluation
					if json.Unmarshal(raw, &e) == nil {
						if now := s.judgementMetrics(&e)["price"]; now > 0 {
							text += fmt.Sprintf(" · 判断时 $%.2f → $%.2f", snap.Metrics["price"], now)
						}
					}
				}
			}
			review = append(review, item{j.CIK, j.Ticker, text})
		}
		if len(j.FalsifyRules) == 0 {
			continue
		}
		raw, _ := s.st.DetailByCIK(run.ID, j.CIK)
		if raw == nil {
			continue
		}
		var e screen.Evaluation
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		if hits := screen.EvalFalsify(j.FalsifyRules, s.judgementMetrics(&e)); len(hits) > 0 {
			row(j.CIK).Falsified = hits
			falsified = append(falsified, item{j.CIK, j.Ticker, hits[0].Text})
		}
	}
	out := map[int]homeRow{}
	for k, v := range rows {
		out[k] = *v
	}
	sortItems := func(xs []item) {
		sort.Slice(xs, func(a, b int) bool { return xs[a].Ticker < xs[b].Ticker })
	}
	sortItems(newIn)
	sortItems(removed)
	sortItems(falsified)
	sortItems(review)
	writeJSON(w, map[string]any{"rows": out, "falsified": orEmpty(falsified), "review": orEmpty(review),
		"newIn": orEmpty(newIn), "removed": orEmpty(removed), "baseline": baseline})
}

func orEmpty[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}

// earnings returns next earnings dates for the current candidates (slow on first call).
func (s *Server) earnings(w http.ResponseWriter, r *http.Request) {
	run, err := s.st.LatestDoneRun()
	if err != nil {
		fail(w, err)
		return
	}
	if run == nil {
		writeJSON(w, map[string]any{})
		return
	}
	cur, err := s.st.Candidates(run.ID)
	if err != nil {
		fail(w, err)
		return
	}
	var ts []calendar.Target
	for cik, t := range cur {
		ts = append(ts, calendar.Target{CIK: cik, Ticker: t})
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	writeJSON(w, s.cal.Many(ctx, ts))
}

// judgementMetrics uses a watchlist close only when it is at least as recent as the evaluation quote.
func (s *Server) judgementMetrics(e *screen.Evaluation) map[string]float64 {
	var live float64
	if wi, _ := s.st.WatchItem(e.CIK); wi != nil {
		var snap alerts.Snapshot
		if json.Unmarshal(wi.Snapshot, &snap) == nil && snap.Price > 0 && snap.Error == "" {
			_, err := time.Parse(time.DateOnly, snap.AsOf)
			var quoteDate string
			if q := e.Quote; q != nil && q.Price > 0 {
				quoteDate = q.Date
			}
			if v := e.Valuation; quoteDate == "" && v != nil && len(v.Series) > 0 {
				// Monthly bars may use the first of the month. Even then, a watch
				// snapshot from an earlier month is certainly older.
				quoteDate = v.Series[len(v.Series)-1].Date
			}
			if err == nil && snap.AsOf >= quoteDate {
				live = snap.Price
			}
		}
	}
	return screen.FalsifyMetrics(e, live)
}

// judgementSnapshot freezes the numbers a judgement was made on, so a review can compare.
func (s *Server) judgementSnapshot(ctx context.Context, cik int, j store.Judgement) json.RawMessage {
	snap := map[string]any{"at": time.Now().UTC().Format(time.RFC3339), "verdict": j.Verdict, "falsifyRules": j.FalsifyRules}
	if run, _ := s.st.LatestDoneRun(); run != nil {
		if raw, _ := s.st.DetailByCIK(run.ID, cik); raw != nil {
			var e screen.Evaluation
			if json.Unmarshal(raw, &e) == nil {
				pipeline.WithMarketContext(ctx, s.cfg, s.pc.Yahoo, &e)
				m := s.judgementMetrics(&e)
				pctx, cancel := context.WithTimeout(ctx, 8*time.Second)
				for name, v := range profile.SegmentProfits(pctx, s.pc, cik) {
					m["segment:"+name] = v
				}
				cancel()
				snap["filingHash"] = e.FilingHash
				snap["snapshotId"] = e.SnapshotID
				snap["metrics"] = m
				snap["dataIssue"] = e.Latest().DataIssue
				if v := e.Valuation; v != nil {
					snap["basis"] = v.Basis
					if v.Multiple != nil && v.Price > 0 && m["price"] > 0 {
						snap["multiple"] = *v.Multiple * (m["price"] / v.Price)
					}
				}
			}
		}
		if briefs, err := s.st.AIBriefs(run.ID); err == nil && briefs[cik] != nil {
			if stance := briefs[cik].Stance(); stance != "" {
				snap["ai"] = stance
			}
		}
	}
	out, _ := json.Marshal(snap)
	return out
}

func (s *Server) getValueParams(w http.ResponseWriter, r *http.Request) {
	cik, _, ok := s.cikOf(r.PathValue("ticker"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	own, err := s.st.ValueParams(cik)
	if err != nil {
		fail(w, err)
		return
	}
	def, err := s.st.ValueParams(0)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, map[string]any{"company": own, "default": def})
}

// putValueParams saves a JSON object of assumptions; the body "null" clears them.
// Without {ticker} in the path it sets the defaults.
func (s *Server) putValueParams(w http.ResponseWriter, r *http.Request) {
	cik := 0
	if t := r.PathValue("ticker"); t != "" {
		c, _, ok := s.cikOf(t)
		if !ok {
			http.NotFound(w, r)
			return
		}
		cik = c
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		http.Error(w, "估值参数请求过大或读取失败", http.StatusBadRequest)
		return
	}
	raw, err := parseValueParams(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.st.SaveValueParams(cik, raw); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
