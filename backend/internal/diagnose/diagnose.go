// Package diagnose asks an AI agent CLI for a second opinion on a company and keeps every
// answer, so diagnoses made at different times (manual, scheduled, after an alert) can be
// compared and rolled up.
package diagnose

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"stockscreener/internal/config"
	"stockscreener/internal/pipeline"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
	"stockscreener/internal/yahoo"
)

type (
	BatchTarget  = store.BatchTarget
	BatchCompany = store.BatchCompany
	BatchStatus  = store.BatchStatus
)

type Settings struct {
	Engine         string `json:"engine"`         // default engine for diagnoses: codex | claude | agy | grok
	Model          string `json:"model"`          // blank = the CLI's default
	Enabled        bool   `json:"enabled"`        // scheduled diagnoses of the watchlist
	IntervalDays   int    `json:"intervalDays"`   // re-diagnose a watched company after this many days
	OnAlert        bool   `json:"onAlert"`        // diagnose a company right after one of its alerts fires
	AutoRollup     bool   `json:"autoRollup"`     // refresh the rollup after each new diagnosis (≥ 2 on record)
	MaxPerDay      int    `json:"maxPerDay"`      // cap on automatic runs per day, to spare the subscription quota
	TimeoutMinutes int    `json:"timeoutMinutes"` // per run
	// X pulse (Grok with X / web search): scheduled alongside diagnoses when enabled.
	XPulseEnabled bool   `json:"xpulseEnabled"`
	XPulseModel   string `json:"xpulseModel"`
}

func DefaultSettings() Settings {
	return Settings{Engine: "codex", Enabled: true, IntervalDays: 7, OnAlert: true, MaxPerDay: 20, TimeoutMinutes: 8}
}

func LoadSettings(raw json.RawMessage) Settings {
	s := DefaultSettings()
	if raw != nil {
		_ = json.Unmarshal(raw, &s)
	}
	if !validEngine(s.Engine) {
		s.Engine = "codex"
	}
	if s.IntervalDays <= 0 {
		s.IntervalDays = 7
	}
	if s.MaxPerDay <= 0 {
		s.MaxPerDay = 20
	}
	if s.TimeoutMinutes <= 0 {
		s.TimeoutMinutes = 8
	}
	return s
}

// Runner coordinates durable SQLite AI jobs across per-engine workers.
type Runner struct {
	st      *store.Store
	cfg     config.Config
	yahoo   *yahoo.Client
	pc      profile.Clients
	work    string
	wake    map[string]chan struct{}
	mu      sync.Mutex
	cancels map[int64]context.CancelFunc
	// settings overrides the stored settings (tests).
	settings func() Settings
	// Peers returns the peer comparison for a ticker in prompt form (set by the API server).
	Peers func(ticker string) map[string]any
}

func New(cfg config.Config, st *store.Store, yc *yahoo.Client, pc profile.Clients) *Runner {
	work, err := filepath.Abs(filepath.Join(cfg.DataDir, "ai")) // the CLIs get it as their working root
	if err != nil {
		work = filepath.Join(cfg.DataDir, "ai")
	}
	wake := make(map[string]chan struct{}, len(Engines))
	for _, e := range Engines {
		wake[e] = make(chan struct{}, 1)
	}
	return &Runner{
		st:      st,
		cfg:     cfg,
		yahoo:   yc,
		pc:      pc,
		work:    work,
		wake:    wake,
		cancels: map[int64]context.CancelFunc{},
	}
}

func (r *Runner) Settings() Settings {
	if r.settings != nil {
		return r.settings()
	}
	raw, _ := r.st.AISettings()
	return LoadSettings(raw)
}

func (r *Runner) signalAll() {
	for _, ch := range r.wake {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Kinds of job, in display order.
var Kinds = []string{"diagnosis", "rollup", "xpulse", "moat"}

func ValidEngine(e string) bool { return validEngine(e) }

// autoEngine is the engine for runs the person did not start: the default, unless that
// one is manual-only, in which case Codex.
func (r *Runner) autoEngine() string {
	if e := r.Settings().Engine; !ManualOnly(e) {
		return e
	}
	return "codex"
}

func (r *Runner) resolveEngine(kind, trigger, engine string) string {
	if kind == "xpulse" {
		return "grok"
	}
	if !validEngine(engine) {
		if trigger == "manual" {
			engine = r.Settings().Engine
		} else {
			engine = r.autoEngine()
		}
	}
	if ManualOnly(engine) && trigger != "manual" {
		log.Printf("diagnose: %s (%s): %s 只在手动触发时使用，改用 %s", kind, trigger, engine, r.autoEngine())
		engine = r.autoEngine()
	}
	return engine
}

// Enqueue adds a durable job unless the same company/kind/engine is already waiting or running.
func (r *Runner) Enqueue(cik int, ticker, kind, trigger, engine string) bool {
	return r.enqueue(store.AIJob{
		CIK:     cik,
		Ticker:  strings.ToUpper(ticker),
		Kind:    kind,
		Trigger: trigger,
		Engine:  engine,
		Auto:    trigger != "manual" && trigger != "batch",
	})
}

func (r *Runner) enqueue(j store.AIJob) bool {
	j.Engine = r.resolveEngine(j.Kind, j.Trigger, j.Engine)
	_, added, err := r.st.EnqueueAIJob(j)
	if err != nil {
		log.Printf("diagnose: enqueue %s %s: %v", j.Ticker, j.Kind, err)
		return false
	}
	if added {
		r.signalAll()
	}
	return added
}

// StartBatch persists a multi-company DAG batch (optional xpulse -> parallel diagnoses -> optional rollup)
// in SQLite and wakes workers immediately.
func (r *Runner) StartBatch(_ context.Context, targets []BatchTarget, engines []string, xpulse, rollup bool) error {
	var keep []string
	for _, e := range engines {
		if ManualOnly(e) {
			return fmt.Errorf("%s 只在手动触发时使用，不能用于批量诊断", e)
		}
		if e != "grok" && validEngine(e) && !slices.Contains(keep, e) {
			keep = append(keep, e)
		}
	}
	if len(keep) == 0 {
		return fmt.Errorf("没有可用于批量诊断的模型")
	}
	rollup = rollup && len(keep) > 1
	rollupEngine := r.autoEngine()
	if !slices.Contains(keep, rollupEngine) {
		rollupEngine = keep[0]
	}
	if _, err := r.st.CreateAIBatch(targets, keep, xpulse, rollup, rollupEngine); err != nil {
		return err
	}
	r.signalAll()
	return nil
}

// CancelBatch cancels all queued jobs in the active batch, allowing in-flight jobs to wrap up.
func (r *Runner) CancelBatch() error {
	_, _, err := r.st.CancelAIBatch()
	if err != nil {
		return err
	}
	r.signalAll()
	return nil
}

type PendingJob struct {
	Kind    string `json:"kind"`
	Engine  string `json:"engine"`
	Active  bool   `json:"active"`
	SkillID int64  `json:"skillId,omitempty"`
}

// Pending lists the company's jobs waiting or running.
func (r *Runner) Pending(cik int) []PendingJob {
	jobs, err := r.st.PendingAIJobs(cik)
	if err != nil {
		return []PendingJob{}
	}
	out := make([]PendingJob, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, PendingJob{
			Kind:    j.Kind,
			Engine:  j.Engine,
			Active:  j.Status == "running",
			SkillID: j.SkillID,
		})
	}
	order := func(k string) int { return slices.Index(slices.Concat(Kinds, []string{"skill"}), k) }
	slices.SortFunc(out, func(a, b PendingJob) int {
		if d := order(a.Kind) - order(b.Kind); d != 0 {
			return d
		}
		if d := slices.Index(Engines, a.Engine) - slices.Index(Engines, b.Engine); d != 0 {
			return d
		}
		return int(a.SkillID - b.SkillID)
	})
	return out
}

type Status struct {
	Settings Settings                `json:"settings"`
	Engines  []EngineStatus          `json:"engines"`
	Queue    int                     `json:"queue"`
	Active   map[string]*store.AIJob `json:"active"`
	Today    int                     `json:"today"` // runs started today (all triggers)
	Batch    *BatchStatus            `json:"batch"`
}

func activeKey(j store.AIJob) string {
	if j.Kind == "skill" {
		return fmt.Sprintf("%d/skill:%d/%s", j.CIK, j.SkillID, j.Engine)
	}
	return fmt.Sprintf("%d/%s/%s", j.CIK, j.Kind, j.Engine)
}

// Status reports settings, durable queue state, and the latest batch; withEngines checks local executables.
func (r *Runner) Status(_ context.Context, withEngines bool) Status {
	queueCount, runningJobs, _ := r.st.AIQueueSnapshot()
	act := make(map[string]*store.AIJob, len(runningJobs))
	for _, j := range runningJobs {
		act[activeKey(*j)] = j
	}
	batch, _ := r.st.LatestAIBatchStatus()
	st := Status{
		Settings: r.Settings(),
		Queue:    queueCount,
		Active:   act,
		Batch:    batch,
	}
	if withEngines {
		for _, e := range Engines {
			st.Engines = append(st.Engines, engineStatus(e))
		}
	}
	st.Today, _ = r.st.DiagnosesSince(dayStart())
	return st
}

func dayStart() string {
	t := time.Now()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location()).UTC().Format(time.RFC3339)
}

// Loop starts adapter-configured workers per engine and schedules watchlist checks.
func (r *Runner) Loop(ctx context.Context) {
	for _, a := range adapters {
		for i := 0; i < a.Concurrency(); i++ {
			go r.worker(ctx, a.Name())
		}
	}
	tick := time.NewTicker(15 * time.Minute)
	defer tick.Stop()
	first := time.After(3 * time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-first:
		case <-tick.C:
		}
		r.schedule()
	}
}

func (r *Runner) schedule() {
	set := r.Settings()
	if !set.Enabled {
		return
	}
	items, err := r.st.Watchlist()
	if err != nil {
		log.Println("diagnose: watchlist:", err)
		return
	}
	due := time.Now().AddDate(0, 0, -set.IntervalDays).UTC().Format(time.RFC3339)
	for _, w := range items {
		// The X pulse goes first so the diagnosis that follows can use it.
		if set.XPulseEnabled {
			if last, err := r.st.LastDiagnosisAt(w.CIK, "xpulse"); err == nil && (last == "" || last < due) {
				r.Enqueue(w.CIK, w.Ticker, "xpulse", "schedule", "grok")
			}
		}
		if last, err := r.st.LastDiagnosisAt(w.CIK, "diagnosis"); err == nil && (last == "" || last < due) {
			r.Enqueue(w.CIK, w.Ticker, "diagnosis", "schedule", "")
		}
	}
}

// AlertFired is the hook the alert scanner calls for each company with newly fired rules.
func (r *Runner) AlertFired(cik int, ticker string, rules []string) {
	if set := r.Settings(); set.OnAlert {
		r.Enqueue(cik, ticker, "diagnosis", "alert:"+strings.Join(rules, "、"), "")
	}
}

func (r *Runner) worker(ctx context.Context, engine string) {
	wake := r.wake[engine]
	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		j, err := r.st.ClaimNextAIJob(engine)
		if err != nil {
			log.Printf("diagnose: claim %s: %v", engine, err)
			select {
			case <-ctx.Done():
				return
			case <-poll.C:
			}
			continue
		}
		if j == nil {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			case <-poll.C:
			}
			continue
		}
		jobCtx, cancel := context.WithCancel(ctx)
		r.mu.Lock()
		r.cancels[j.ID] = cancel
		r.mu.Unlock()

		runErr := r.runJob(jobCtx, *j)

		cancel()
		r.mu.Lock()
		delete(r.cancels, j.ID)
		r.mu.Unlock()

		if _, ferr := r.st.FinishAIJob(j.ID, runErr); ferr != nil {
			log.Printf("diagnose: finish job %d (%s): %v", j.ID, j.Ticker, ferr)
		}
		r.signalAll()
		if runErr != nil {
			log.Printf("diagnose: %s %s %s (%s): %v", j.Ticker, j.Kind, j.Engine, j.Trigger, runErr)
		}
	}
}

func (r *Runner) runJob(ctx context.Context, j store.AIJob) error {
	set := r.Settings()
	if j.Auto {
		if n, _ := r.st.DiagnosesSince(dayStart()); n >= set.MaxPerDay {
			return fmt.Errorf("今天的自动诊断已达上限 %d 次，跳过", set.MaxPerDay)
		}
	}
	o := runOpts{Engine: set.Engine, Model: set.Model, Timeout: time.Duration(set.TimeoutMinutes) * time.Minute}
	if j.Engine != "" && j.Engine != o.Engine {
		o.Engine, o.Model = j.Engine, "" // not the default engine: use that CLI's own default model
	}
	if j.Kind == "xpulse" {
		o.Engine, o.Model, o.Search = "grok", set.XPulseModel, true
		o.Timeout = max(o.Timeout, 12*time.Minute) // searching takes longer
	}
	if j.Kind == "skill" {
		return r.runSkill(ctx, j, o)
	}
	d := store.Diagnosis{CIK: j.CIK, Ticker: j.Ticker, Kind: j.Kind, Trigger: j.Trigger, Engine: o.Engine, Model: o.Model}
	start := time.Now()
	var res json.RawMessage
	var err error
	switch j.Kind {
	case "moat", "diagnosis":
		res, d.Model, err = r.runCoreSpec(ctx, o, j.Kind, &d)
	case "rollup":
		res, d.Model, err = r.rollup(ctx, o, &d)
	case "xpulse":
		res, d.Model, err = r.xpulse(ctx, o, &d)
	default:
		err = fmt.Errorf("未知诊断类型 %q", j.Kind)
	}
	d.DurationMs = time.Since(start).Milliseconds()
	if err != nil {
		d.Error = err.Error()
	}
	d.Result = res
	if _, serr := r.st.SaveDiagnosis(d); serr != nil {
		return serr
	}
	if err == nil && j.Kind == "diagnosis" && j.BatchID == 0 && set.AutoRollup {
		if hist, _ := r.st.Diagnoses(j.CIK, "diagnosis", 20); countOK(hist) >= 2 {
			r.enqueue(store.AIJob{CIK: j.CIK, Ticker: j.Ticker, Kind: "rollup", Trigger: "auto", Auto: true})
		}
	}
	return err
}

func countOK(ds []store.Diagnosis) int {
	n := 0
	for _, d := range ds {
		if d.Error == "" {
			n++
		}
	}
	return n
}

// inputs: everything a prompt about one company is built from.
type inputs struct {
	peerBars map[string][]yahoo.Bar
	daily    []yahoo.Bar
	asof     string
	e        *screen.Evaluation
	p        *profile.Profile
	j        *store.Judgement
	last     *store.Diagnosis
	pulse    *store.Diagnosis
	live     *liveQuote
	peers    map[string]any
}

// Prompt builds the diagnosis prompt for a company (also offered for copy-paste into a chat).
func (r *Runner) Prompt(ctx context.Context, cik int) (string, *screen.Evaluation, *liveQuote, error) {
	in, err := r.gather(ctx, cik)
	if err != nil {
		return "", nil, nil, err
	}
	spec, _ := SpecByID("diagnosis")
	in.asof = time.Now().Format(time.DateOnly)
	view, err := spec.BuildView(in)
	if err != nil {
		return "", nil, nil, err
	}
	body, err := json.Marshal(view)
	if err != nil {
		return "", nil, nil, err
	}
	return spec.Instructions + "\n" + string(body), in.e, in.live, nil
}

func (r *Runner) gather(ctx context.Context, cik int) (*inputs, error) {
	run, err := r.st.LatestDoneRun()
	if err != nil || run == nil {
		return nil, fmt.Errorf("还没有完成的筛选")
	}
	raw, err := r.st.DetailByCIK(run.ID, cik)
	if err != nil || raw == nil {
		return nil, fmt.Errorf("该公司不在最近一次筛选结果中")
	}
	var e screen.Evaluation
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, err
	}
	pipeline.WithMarketContext(ctx, r.cfg, r.yahoo, &e)
	if !e.HasSnapshot() {
		return nil, fmt.Errorf("请先更新最新数据以生成财报快照")
	}
	pctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	p := profile.Build(pctx, r.pc, profile.Company{CIK: e.CIK, Ticker: e.Ticker, Name: e.Name})
	cancel()
	j, _ := r.st.Judgement(cik)
	var last *store.Diagnosis
	if hist, _ := r.st.Diagnoses(cik, "diagnosis", 10); len(hist) > 0 {
		for i := range hist {
			if hist[i].Error == "" && store.MatchesFiling(hist[i].FilingHash, hist[i].SnapshotID, e.FilingHash, e.SnapshotID) {
				last = &hist[i]
				break
			}
		}
	}
	var live *liveQuote
	var pulse *store.Diagnosis
	if xs, _ := r.st.Diagnoses(cik, "xpulse", 5); len(xs) > 0 {
		for i := range xs {
			if xs[i].Error == "" && xs[i].At >= time.Now().AddDate(0, 0, -10).UTC().Format(time.RFC3339) {
				pulse = &xs[i]
				break
			}
		}
	}
	var peers map[string]any
	if r.Peers != nil {
		peers = r.Peers(e.Ticker)
	}
	return &inputs{e: &e, p: p, j: j, last: last, pulse: pulse, live: live, peers: peers}, nil
}

func populateDiagMeta(e *screen.Evaluation, live *liveQuote, d *store.Diagnosis) {
	d.FilingHash = e.FilingHash
	d.SnapshotID = e.SnapshotID
	d.Basis = e.Latest().End
	if v := e.Valuation; v != nil {
		d.Basis = v.Basis
	}
	d.Price = e.CurrentPrice()
	if live != nil {
		d.Price = live.Price
	}
}

func (r *Runner) runCoreSpec(ctx context.Context, o runOpts, specID string, d *store.Diagnosis) (json.RawMessage, string, error) {
	spec, ok := SpecByID(specID)
	if !ok {
		return nil, o.Model, fmt.Errorf("未知分析规格 %q", specID)
	}
	in, err := r.gather(ctx, d.CIK)
	if err != nil {
		return nil, o.Model, err
	}
	populateDiagMeta(in.e, in.live, d)
	in.asof = time.Now().Format(time.DateOnly)
	view, err := spec.BuildView(in)
	if err != nil {
		return nil, o.Model, err
	}
	body, err := json.Marshal(view)
	if err != nil {
		return nil, o.Model, err
	}
	out, err := run(ctx, o, r.work, spec.Instructions+"\n"+string(body), spec.Schema)
	if err != nil {
		return nil, o.Model, err
	}
	if m, err := json.Marshal(out.Meta); err == nil {
		d.Meta = m
	}
	res := out.JSON
	if spec.Validate != nil {
		res, err = spec.Validate(out.JSON)
		if err != nil {
			return out.JSON, out.Model, err
		}
	}
	return res, out.Model, nil
}

func (r *Runner) rollup(ctx context.Context, o runOpts, d *store.Diagnosis) (json.RawMessage, string, error) {
	hist, err := r.st.Diagnoses(d.CIK, "diagnosis", 12)
	if err != nil {
		return nil, o.Model, err
	}
	latest, err := r.st.LatestDoneRun()
	if err != nil || latest == nil {
		return nil, o.Model, fmt.Errorf("缺少当前快照")
	}
	raw, err := r.st.DetailByCIK(latest.ID, d.CIK)
	var current screen.Evaluation
	if err != nil || json.Unmarshal(raw, &current) != nil || !current.HasSnapshot() {
		return nil, o.Model, fmt.Errorf("请先更新财报快照")
	}
	if current.FilingHash == "" {
		current.FilingHash = current.Company.FilingHash()
	}
	d.FilingHash = current.FilingHash
	d.SnapshotID = current.SnapshotID
	ok := hist[:0:0]
	for _, h := range hist {
		if h.Error == "" && store.MatchesFiling(h.FilingHash, h.SnapshotID, d.FilingHash, d.SnapshotID) {
			ok = append(ok, h)
		}
	}
	if len(ok) < 2 {
		return nil, o.Model, fmt.Errorf("至少需要 2 次成功的诊断才能汇总（现有 %d 次）", len(ok))
	}
	d.Basis, d.Price = ok[0].Basis, ok[0].Price
	name := d.Ticker
	if current.Name != "" {
		name = current.Name
	}
	spec, _ := SpecByID("rollup")
	out, err := run(ctx, o, r.work, buildRollupPrompt(d.Ticker, name, ok, time.Now()), spec.Schema)
	if err != nil {
		return nil, o.Model, err
	}
	if m, err := json.Marshal(out.Meta); err == nil {
		d.Meta = m
	}
	res, err := spec.Validate(out.JSON)
	return res, out.Model, err
}

// xpulse asks Grok, with X and web search, what X has been saying about the company in the last 30 days.
func (r *Runner) xpulse(ctx context.Context, o runOpts, d *store.Diagnosis) (json.RawMessage, string, error) {
	run0, err := r.st.LatestDoneRun()
	if err != nil || run0 == nil {
		return nil, o.Model, fmt.Errorf("还没有完成的筛选")
	}
	raw, err := r.st.DetailByCIK(run0.ID, d.CIK)
	if err != nil || raw == nil {
		return nil, o.Model, fmt.Errorf("该公司不在最近一次筛选结果中")
	}
	var e screen.Evaluation
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, o.Model, err
	}
	d.FilingHash = e.FilingHash
	if d.FilingHash == "" && e.SnapshotID != "" {
		d.FilingHash = e.Company.FilingHash()
	}
	d.SnapshotID = e.SnapshotID
	if v := e.Valuation; v != nil {
		d.Basis, d.Price = v.Basis, v.Price
	}
	spec, _ := SpecByID("xpulse")
	out, err := run(ctx, o, r.work, buildXPulsePrompt(&e, time.Now()), spec.Schema)
	if err != nil {
		return nil, o.Model, err
	}
	if m, err := json.Marshal(out.Meta); err == nil {
		d.Meta = m
	}
	var res XPulse
	if err := json.Unmarshal(out.JSON, &res); err != nil || res.Summary == "" {
		return out.JSON, out.Model, fmt.Errorf("返回结果缺少必要字段")
	}
	if n := verifyPosts(res.Posts); n > 0 {
		res.Coverage = strings.TrimSpace(fmt.Sprintf("%s（系统核对：%d / %d 条帖子的链接与日期对不上，已标为可疑）", res.Coverage, n, len(res.Posts)))
	}
	b, _ := json.Marshal(res)
	return b, out.Model, nil
}
